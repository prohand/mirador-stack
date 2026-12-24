// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/base"
	"mirador-stack/internal/server/fluxbloques"
	"mirador-stack/internal/server/stockage"
)

// Liste de blocage (demande du 27/11) : désactivée par défaut, code 2FA
// pour l'activer, adresse de lecture montrée une fois, adresses jamais
// bloquées écartées, lue sans session ni liste d'adresses autorisées.
func TestListeBlocage(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	m := b.h.maintenant()
	db, err := base.Ouvrir(filepath.Join(t.TempDir(), "flux.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	e, err := fluxbloques.Nouveau(ctx, fluxbloques.Options{DB: db, Maintenant: b.h.maintenant})
	if err != nil {
		t.Fatal(err)
	}
	so, _ := fluxbloques.Nouveau(ctx, fluxbloques.Options{Maintenant: b.h.maintenant})
	b.c.opt.Flux = fluxbloques.NouveauFlux(e, so)
	h := m.Unix()/3600*3600 - 3600
	for _, x := range []struct {
		ip, pf string
		n      int
	}{
		{"203.0.113.5", "fw", 10}, {"203.0.113.5", "vps", 3}, // 2 pare-feu
		{"198.51.100.7", "fw", 900},  // très insistante
		{"198.51.100.8", "fw", 20},   // trop peu
		{"192.168.1.20", "fw", 5000}, // LAN
		{"198.51.100.9", "fw", 800},  // exclue par l'utilisateur
		{"198.51.100.23", "fw", 800}, // SSH « connue »
		{"9.9.9.9", "fw", 800},       // résolveur DNS public
	} {
		if _, err := db.Exec(`INSERT INTO heures(heure, genre, a, b, n) VALUES (?, 'i', ?, ?, ?)`, h, x.ip, x.pf, x.n); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := b.c.db.Exec(`INSERT INTO ssh_connues(prefixe, machine, par, le) VALUES ('198.51.100.23/32', 'web1', 'admin', 0)`); err != nil {
		t.Fatal(err)
	}
	cl, secret := b.premierAdmin("admin", mdpAdmin)
	if _, corps, _ := b.get(cl, "/blocked-flows?vue=blocage"); !strings.Contains(corps, "<h2>Liste de blocage</h2>") || !strings.Contains(corps, "désactivée") {
		t.Fatal("carte « Liste de blocage » absente ou active par défaut")
	}
	reglages := func(code string) {
		v := url.Values{"csrf": {b.csrf(cl, "/blocked-flows?vue=blocage")}, "action": {"reglages"}, "actif": {"1"},
			"min_pare_feux": {"2"}, "min_blocages": {"500"}, "jours": {"7"}, "exclus": {"192.0.2.1\r\n198.51.100.9\r\n2001:db8::1"}} // une par ligne (SPEC § 322)
		if code != "" {
			v.Set("code", code)
		}
		b.post(cl, "/blocked-flows/block", v)
	}
	reglages(b.code(secret)) // activer : code 2FA (ou mode administration ouvert)
	if r := b.c.lireBlocage(ctx); !r.Actif || r.Exclus != "192.0.2.1\n198.51.100.9\n2001:db8::1" {
		t.Fatalf("réglage : %+v", r)
	}
	_, corps, _ := b.post(cl, "/blocked-flows/block", url.Values{"csrf": {b.csrf(cl, "/blocked-flows?vue=blocage")}, "action": {"jeton"}})
	adresse := regexp.MustCompile(`https://[^<\s]+/blocklist/[A-Za-z0-9_-]+\.txt`).FindString(corps)
	if adresse == "" {
		t.Fatalf("adresse de lecture non montrée :\n%s", corps)
	}
	if r := b.c.lireBlocage(ctx); strings.Contains(adresse, r.Jeton) || len(r.Jeton) != 64 {
		t.Error("jeton gardé en clair")
	}
	chemin := adresse[strings.Index(adresse, "/blocklist/"):]
	// Sans session, et même avec une liste d'adresses autorisées.
	sec := SecuriteDefaut()
	sec.IPs = "192.0.2.0/24"
	b.c.securite.Store(&sec)
	anonyme := b.client()
	code, liste, _ := b.get(anonyme, chemin)
	if code != http.StatusOK || liste != "" {
		t.Fatalf("liste sans confirmation : %d %q", code, liste)
	}
	// Proposées sur la carte, les adresses protégées exceptées ; confirmées
	// une par une par un administrateur (SPEC § 303).
	b.c.securite.Store(func() *Securite { s := SecuriteDefaut(); return &s }())
	_, corps, _ = b.get(cl, "/blocked-flows?vue=blocage")
	for ip, voulu := range map[string]bool{"198.51.100.7": true, "203.0.113.5": true, "9.9.9.9": false,
		"198.51.100.8": false, "198.51.100.9": false, "198.51.100.23": false, "192.168.1.20": false} {
		if strings.Contains(corps, `name="ip" value="`+ip+`"`) != voulu {
			t.Errorf("%s proposée : %v attendu", ip, voulu)
		}
	}
	confirmer := func(ips ...string) {
		b.post(cl, "/blocked-flows/block", url.Values{"csrf": {b.csrf(cl, "/blocked-flows?vue=blocage")}, "action": {"confirmer"}, "ip": ips})
	}
	confirmer()                              // rien de coché
	confirmer("198.51.100.7", "9.9.9.9")     // une adresse protégée : tout est refusé
	confirmer("198.51.100.7", "192.168.1.2") // LAN
	if r := b.c.lireBlocage(ctx); len(r.Ajouts) != 0 {
		t.Fatalf("confirmation refusée mais enregistrée : %+v", r.Ajouts)
	}
	// Une ligne fausse : son numéro est dit, le texte tapé est gardé (SPEC § 323).
	b.post(cl, "/blocked-flows/block", url.Values{"csrf": {b.csrf(cl, "/blocked-flows?vue=blocage")}, "action": {"reglages"}, "actif": {"1"},
		"min_pare_feux": {"2"}, "min_blocages": {"500"}, "jours": {"7"}, "exclus": {"192.0.2.1 # bureau\r\n192.0.2.300"}})
	_, corps, _ = b.get(cl, "/blocked-flows?vue=blocage")
	if !strings.Contains(corps, "2 (192.0.2.300)") || !strings.Contains(corps, "192.0.2.1 # bureau") {
		t.Error("ligne fausse : numéro ou texte tapé absent de la page")
	}
	// « C'est à moi » : protégée, plus jamais proposée ; deux fois, une seule ligne.
	for range 2 {
		b.post(cl, "/blocked-flows/block", url.Values{"csrf": {b.csrf(cl, "/blocked-flows?vue=blocage")}, "action": {"proteger"}, "ip": {"203.0.113.5"}})
	}
	if r := b.c.lireBlocage(ctx); r.Exclus != "192.0.2.1\n198.51.100.9\n2001:db8::1\n203.0.113.5" {
		t.Fatalf("adresse protégée : %q", r.Exclus)
	}
	_, corps, _ = b.get(cl, "/blocked-flows?vue=blocage")
	if strings.Contains(corps, `name="ip" value="203.0.113.5"`) {
		t.Error("adresse protégée encore proposée")
	}
	if !strings.Contains(corps, "Qui lit la liste") || strings.Contains(corps, "La faire lire par OPNsense") {
		t.Error("lecture de la liste pas montrée")
	}
	confirmer("198.51.100.7")
	if code, liste, _ := b.get(anonyme, chemin); code != http.StatusOK || liste != "198.51.100.7\n" {
		t.Fatalf("liste confirmée : %d %q", code, liste)
	}
	if _, corps, _ := b.get(cl, "/blocked-flows?vue=blocage"); strings.Contains(corps, `name="ip" value="198.51.100.7"> `) {
		t.Error("adresse confirmée encore proposée")
	}
	// Sans confirmation : choix explicite.
	r := b.c.lireBlocage(ctx)
	r.Auto = true
	if err := b.c.ecrireBlocage(ctx, r, "test", "test", "", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	if code, liste, _ := b.get(anonyme, chemin); code != http.StatusOK || liste != "198.51.100.7\n" {
		t.Fatalf("liste automatique : %d %q", code, liste)
	}
	b.c.securite.Store(&sec)
	if code, _, _ := b.get(anonyme, "/blocklist/mauvais.txt"); code != http.StatusNotFound {
		t.Errorf("mauvais jeton : %d", code)
	}
	resp, err := anonyme.Get(b.srv.URL + "/blocklist/install.sh")
	if err != nil {
		t.Fatal(err)
	}
	script, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(script), "table inet $TABLE") {
		t.Errorf("script : %d", resp.StatusCode)
	}
	// Désactivée : plus rien.
	b.c.securite.Store(func() *Securite { s := SecuriteDefaut(); return &s }())
	b.post(cl, "/blocked-flows/block", url.Values{"csrf": {b.csrf(cl, "/blocked-flows?vue=blocage")}, "action": {"reglages"},
		"min_pare_feux": {"2"}, "min_blocages": {"500"}, "jours": {"7"}})
	if code, _, _ := b.get(anonyme, chemin); code != http.StatusNotFound {
		t.Errorf("liste désactivée encore lisible : %d", code)
	}
}

// Adresse avec zone (« 2a00::1%x ») dans une ligne de pare-feu : jamais
// publiée, car mirador-blocage refuse toute la liste pour une seule ligne
// inattendue. Vaut aussi pour les lignes déjà en base, même nombreuses.
func TestListeBlocageSansZone(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	m := b.h.maintenant()
	db, err := base.Ouvrir(filepath.Join(t.TempDir(), "flux.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	e, err := fluxbloques.Nouveau(ctx, fluxbloques.Options{DB: db, Maintenant: b.h.maintenant})
	if err != nil {
		t.Fatal(err)
	}
	so, _ := fluxbloques.Nouveau(ctx, fluxbloques.Options{Maintenant: b.h.maintenant})
	b.c.opt.Flux = fluxbloques.NouveauFlux(e, so)

	// Lignes reçues de deux machines, puis écrites en base.
	for _, hote := range []string{"web1", "web2"} {
		for _, src := range []string{"2a00::1%x", "2a00::2", "::ffff:45.0.0.1", "2A00:0:0:1:2:3:4:ABCD", "64:ff9b::45.0.0.2"} {
			b.c.opt.Flux.Lignes(false, []stockage.Ligne{{T: m.UnixMilli(), Msg: "IN=eth0 OUT= SRC=" + src + " ", Champs: map[string]string{"host": hote, "ident": "kernel"}}})
		}
	}
	e.Ecrire(ctx, true)
	// Déjà en base avant la mise à jour : assez d'adresses avec zone, plus
	// bloquées que les autres, pour prendre toutes les places.
	if _, err := db.Exec(`WITH RECURSIVE s(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM s WHERE i < ?)
		INSERT INTO heures(heure, genre, a, b, n) SELECT ?, 'i', '2a00::1%z' || i, 'web1', 900000 FROM s`,
		maxBlocage+500, m.Unix()/3600*3600-3600); err != nil {
		t.Fatal(err)
	}

	r := blocageDefaut()
	r.Ajouts = []AjoutBlocage{{IP: "2a00::3%x", Jusqu: m.Add(time.Hour).Unix()}, {IP: "45.0.0.3", Jusqu: m.Add(time.Hour).Unix()}}
	r.Auto = true
	calculee, _ := b.c.calculerBlocage(ctx, r, m.Add(time.Minute))
	liste := calculee.Publiees
	if attendu := []string{"2a00::1:2:3:4:abcd", "2a00::2", "45.0.0.1", "45.0.0.3", "64:ff9b::2d00:2"}; !slices.Equal(liste, attendu) {
		t.Errorf("liste : %q, attendu %q", liste, attendu)
	}
	// Chaque ligne passe le contrôle du script fourni.
	motif := regexp.MustCompile(`grep -Evq '([^']+)'`).FindSubmatch(statiques["/static/mirador-blocage.sh"].brut)
	if motif == nil {
		t.Fatal("contrôle des lignes introuvable dans mirador-blocage.sh")
	}
	accepte := regexp.MustCompile(string(motif[1]))
	for _, a := range liste {
		if !accepte.MatchString(a) {
			t.Errorf("ligne refusée par mirador-blocage : %q", a)
		}
	}
}

// Script des VPS (SPEC § 321) : la table filtre ce qui arrive au serveur et
// ce qui le traverse (ports publiés par Docker), avec les mêmes adresses.
func TestScriptBlocageChaines(t *testing.T) {
	s := string(statiques["/static/mirador-blocage.sh"].brut)
	for _, crochet := range []string{"input", "forward"} {
		_, suite, ok := strings.Cut(s, "hook "+crochet+" priority -10; policy accept;")
		if !ok {
			t.Errorf("chaîne %s absente", crochet)
			continue
		}
		chaine, _, _ := strings.Cut(suite, `echo "  }"`)
		if !strings.Contains(chaine, "ip saddr @v4 drop") || !strings.Contains(chaine, "ip6 saddr @v6 drop") {
			t.Errorf("chaîne %s : %q", crochet, chaine)
		}
	}
}

// « Jamais bloquées » : notes après « # », toutes les lignes fausses dites.
func TestLireExclus(t *testing.T) {
	p, err := lireExclus("192.0.2.1 # bureau, étage 2\r\n\n# rien\n2001:db8:1::/48\n198.51.100.1, 198.51.100.2")
	if err != nil || len(p) != 4 {
		t.Errorf("%v, %v", p, err)
	}
	if _, err := lireExclus("192.0.2.1\nx\n192.0.2.2\n192.0.2.300"); err == nil || !strings.HasSuffix(err.Error(), ": 2 (x), 4 (192.0.2.300)") {
		t.Errorf("lignes fausses : %v", err)
	}
}

// Qui lit la liste : 50 adresses au plus (les plus vieilles partent), en
// retard après 3 h, nom de la machine reconnu.
func TestLecteursBlocage(t *testing.T) {
	var l lecteursBlocage
	m := time.Unix(1_800_000_000, 0)
	for i := range maxLecteursBlocage + 5 {
		l.noter(netip.AddrFrom4([4]byte{192, 0, 2, byte(i)}), m.Add(time.Duration(i)*time.Minute))
	}
	vus := l.vus([]adresseConnue{{"web1", netip.MustParsePrefix("192.0.2.54/32")}}, m.Add(3*time.Hour+30*time.Minute))
	if len(vus) != maxLecteursBlocage || vus[0].IP != "192.0.2.54" || vus[0].Nom != "web1" || vus[0].Retard {
		t.Fatalf("%d lecteurs, premier : %+v", len(vus), vus[0])
	}
	if d := vus[len(vus)-1]; d.IP != "192.0.2.5" || !d.Retard {
		t.Errorf("dernier : %+v", d)
	}
	l.oublier()
	if len(l.vus(nil, m)) != 0 {
		t.Error("lecteurs gardés après une nouvelle adresse")
	}
}
