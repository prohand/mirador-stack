// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/ipam"
	"mirador-stack/internal/server/sauvegarde"
	essais "mirador-stack/internal/sondes"
)

// Corrections de la revue du 10/12 (SPEC § 181).

// Point 1 : import d'un export « avec secrets chiffrés » où l'adresse du
// contrôleur UniFi a été changée : le mot de passe chiffré ne suit pas.
func TestRevue1012ImportChiffreAdresse(t *testing.T) {
	b := nouveauBanc(t)
	c, secret := b.premierAdmin("admin", mdpAdmin)
	ctx := context.Background()
	csrf := b.csrf(c, "/machines")
	if _, err := b.c.db.Exec(`INSERT INTO machines(nom, statut, type, cree_le) VALUES ('collecteur-lan', 'approuvee', 'collecteur', 1), ('unifi', 'approuvee', 'agent', 1)`); err != nil {
		t.Fatal(err)
	}
	idC, _ := flotte.IDMachine(ctx, b.c.db, "collecteur-lan")
	idU, _ := flotte.IDMachine(ctx, b.c.db, "unifi")
	_ = flotte.RattacherEquipement(ctx, b.c.db, idC, idU, "admin", time.Now())
	f := url.Values{"csrf": {csrf}, "action": {"unifi"}, "machine": {"unifi"}, "adresse": {"https://192.168.1.5/"}, "mode": {"compte"},
		"utilisateur": {"lecture"}, "secret": {"mot-de-passe-unifi"}, "sites": {"default"}, "code": {b.code(secret)}}
	b.post(c, "/machines/collecteur-lan", f)
	avant, _, _ := flotte.ConfigMachine(ctx, b.c.db, idC)
	if !strings.Contains(string(avant), "192.168.1.5") {
		t.Fatalf("UniFi non enregistré : %s", avant)
	}
	// Export avec les secrets chiffrés (mode administration ouvert).
	code, yml, _ := b.post(c, "/settings/export.yaml", url.Values{"csrf": {b.csrf(c, "/settings/export")}})
	if code != http.StatusOK || !strings.Contains(yml, "chiffre:v1:") {
		t.Fatalf("export avec secrets : %d", code)
	}
	importer := func(doc string) string {
		_, rap := b.postFichier(c, "/settings/import", url.Values{"csrf": {b.csrf(c, "/settings/export")}, "parties": {"agents"}}, doc)
		return rap
	}
	// Même fichier : accepté (rien ne change de destination).
	if rap := importer(yml); strings.Contains(rap, "ÉCHEC — secret") {
		t.Errorf("ré-import identique refusé : %s", rap)
	}
	// Adresse changée, chiffré gardé : refusé.
	rap := importer(strings.Replace(yml, "https://192.168.1.5", "https://192.168.1.66", 1))
	apres, _, _ := flotte.ConfigMachine(ctx, b.c.db, idC)
	if strings.Contains(string(apres), "192.168.1.66") {
		t.Error("mot de passe UniFi chiffré envoyé vers une autre adresse par l'import")
	}
	if !strings.Contains(rap, "secret gardé alors que « adresse » change") {
		t.Errorf("message clair absent du rapport")
	}
}

// Point 2 (export) : un reste « config_agent:machine:<id> » sans machine
// (base d'avant la migration 0055) n'est pas exporté sous « machine: ».
func TestRevue1012ExportOrphelin(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	if _, err := b.c.db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le) VALUES ('config_agent:machine:999', '{"intervalle":"77s"}', 1)`); err != nil {
		t.Fatal(err)
	}
	code, yml, _ := b.get(c, "/settings/export.yaml")
	if code != http.StatusOK || strings.Contains(yml, "77s") || strings.Contains(yml, "machine:'") {
		t.Errorf("reste d'une machine supprimée exporté (%d)", code)
	}
}

// Point 3 : plages libres calculées sur les adresses prises (même résultat
// qu'un parcours adresse par adresse), et rapides pour un /8.
func TestRevue1012PlagesLibres(t *testing.T) {
	// reference : l'ancien calcul, adresse par adresse (petits réseaux).
	reference := func(p netip.Prefix, prises map[netip.Addr]bool, n int) []string {
		p = p.Masked()
		premiere, derniere := p.Addr(), p.Addr()
		for i := 1; i < 1<<(32-p.Bits()); i++ {
			derniere = derniere.Next()
		}
		if p.Bits() <= 30 {
			premiere, derniere = premiere.Next(), derniere.Prev()
		}
		var out []string
		for a := premiere; a.IsValid() && a.Compare(derniere) <= 0 && len(out) < n; a = a.Next() {
			if prises[a] {
				continue
			}
			fin, k := a, 1
			for x := a.Next(); x.IsValid() && x.Compare(derniere) <= 0 && !prises[x]; x = x.Next() {
				fin, k = x, k+1
			}
			if fin == a {
				out = append(out, a.String())
			} else {
				out = append(out, a.String()+" à "+fin.String()+" ("+strconv.Itoa(k)+")")
			}
			a = fin
		}
		return out
	}
	for _, cas := range []struct {
		p      string
		prises []string
		n      int
	}{
		{"192.168.10.0/24", []string{"192.168.10.1", "192.168.10.2", "192.168.10.50", "192.168.10.254", "10.0.0.1"}, 50},
		{"192.168.10.0/24", []string{"192.168.10.10", "192.168.10.12", "192.168.10.14"}, 2},
		{"192.168.10.0/24", nil, 50},
		{"192.168.10.0/28", []string{"192.168.10.1", "192.168.10.14", "192.168.10.14"}, 50},
		{"192.168.10.0/30", []string{"192.168.10.1"}, 50},
		{"192.168.10.0/31", []string{"192.168.10.1"}, 50},
		{"192.168.10.7/32", nil, 50},
		{"192.168.10.7/32", []string{"192.168.10.7"}, 50},
	} {
		p := netip.MustParsePrefix(cas.p)
		var as []ipam.Adresse
		prises := map[netip.Addr]bool{}
		for _, x := range cas.prises {
			a := netip.MustParseAddr(x)
			as = append(as, ipam.Adresse{IP: a})
			prises[a] = true
		}
		as = append(as, ipam.Adresse{IP: netip.MustParseAddr("192.168.10.3"), Libre: true}) // bail libéré : pas pris
		got, want := plagesLibres(p, as, cas.n), reference(p, prises, cas.n)
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%s %v : %v, attendu %v", cas.p, cas.prises, got, want)
		}
	}
	// Un /8 : réponse immédiate (avant : ~0,4 s de CPU par requête).
	debut := time.Now()
	got := plagesLibres(netip.MustParsePrefix("10.0.0.0/8"), []ipam.Adresse{{IP: netip.MustParseAddr("10.0.0.5")}}, 50)
	if d := time.Since(debut); d > 20*time.Millisecond || len(got) != 2 || got[1] != "10.0.0.6 à 10.255.255.254 (16777209)" {
		t.Errorf("/8 : %v en %s", got, d)
	}
}

// Point 4 : appliquerConservation appelé en même temps (boucle et
// formulaire) : une seule application de la réduction échue, une seule
// ligne d'audit, pas de course (à lancer avec -race).
func TestRevue1012ConservationConcurrente(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	t0 := b.h.maintenant()
	actuelle, err := LireConservation(ctx, b.c.db)
	if err != nil {
		t.Fatal(err)
	}
	reduite := actuelle
	reduite.Logs /= 2
	if attente, err := EcrireConservation(ctx, b.c.db, reduite, "admin", "", t0); err != nil || !attente {
		t.Fatalf("réduction non mise en attente : %v %v", attente, err)
	}
	var g sync.WaitGroup
	for range 8 {
		g.Add(1)
		go func() {
			defer g.Done()
			b.c.appliquerConservation(ctx, t0.Add(DelaiReduction+time.Minute))
		}()
	}
	g.Wait()
	if n := b.nbAudit("conservation_reduction_appliquee"); n != 1 {
		t.Errorf("réduction appliquée %d fois (audit), attendu 1", n)
	}
}

// Point 5 : en IPv6, la limite des appels /ping/, /status/, /blocklist/
// compte par /64.
func TestRevue1012CleLimite(t *testing.T) {
	for adresse, cle := range map[string]string{
		"192.0.2.7":                "192.0.2.7",
		"::ffff:192.0.2.7":         "192.0.2.7",
		"2001:db8:1:2:aaaa::1":     "2001:db8:1:2::/64",
		"2001:db8:1:2:bbbb:cc::99": "2001:db8:1:2::/64",
		"2001:db8:1:3::1":          "2001:db8:1:3::/64",
	} {
		if got := cleLimite(netip.MustParseAddr(adresse)); got != cle {
			t.Errorf("%s → %s, attendu %s", adresse, got, cle)
		}
	}
	var l limitePing
	m := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	for i := range 60 {
		a := netip.MustParseAddr("2001:db8:1:2::" + strconv.FormatInt(int64(i+1), 16))
		if !l.permis(cleLimite(a), m) {
			t.Fatalf("appel %d refusé", i+1)
		}
	}
	if l.permis(cleLimite(netip.MustParseAddr("2001:db8:1:2::ffff")), m) {
		t.Error("61e appel du même /64 (autre adresse) accepté")
	}
	if !l.permis(cleLimite(netip.MustParseAddr("2001:db8:1:3::1")), m) {
		t.Error("autre /64 refusé")
	}
}

// Point 6 : si la ligne d'audit ne peut pas être écrite, ni export ni
// téléchargement de sauvegarde.
func TestRevue1012AuditObligatoire(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	b.c.opt.Donnees = t.TempDir()
	dossier := sauvegarde.DossierArchives(b.c.opt.Donnees)
	nom := "mirador-20261110-031700.sauvegarde"
	if err := os.MkdirAll(dossier, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dossier, nom), []byte("contenu de l'archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, corps, _ := b.get(c, "/settings/backups/download/"+nom); code != http.StatusOK || corps != "contenu de l'archive" {
		t.Fatalf("téléchargement normal : %d", code)
	}
	if _, err := b.c.db.Exec(`CREATE TRIGGER audit_en_panne BEFORE INSERT ON audit
		WHEN NEW.action IN ('export_configuration', 'sauvegarde_telechargee') BEGIN SELECT RAISE(ABORT, 'audit en panne'); END`); err != nil {
		t.Fatal(err)
	}
	if code, corps, _ := b.get(c, "/settings/backups/download/"+nom); code != http.StatusInternalServerError || strings.Contains(corps, "contenu de l'archive") {
		t.Errorf("téléchargement sans audit : %d", code)
	}
	if code, corps, _ := b.post(c, "/settings/export.yaml", url.Values{"csrf": {b.csrf(c, "/settings/export")}}); code != http.StatusInternalServerError || strings.Contains(corps, "version:") {
		t.Errorf("export avec secrets sans audit : %d", code)
	}
	if code, corps, _ := b.get(c, "/settings/export.yaml"); code != http.StatusInternalServerError || strings.Contains(corps, "version:") {
		t.Errorf("export sans audit : %d", code)
	}
}

// Point 7 : identifiants et requête d'une cible de sonde cachés au rôle
// lecture ; l'admin voit tout.
func TestRevue1012CibleSonde(t *testing.T) {
	for cible, vue := range map[string]string{
		"https://user:motdepasse@cloud.example.org/api?token=SECRET": "https://cloud.example.org/api…",
		"https://cloud.example.org/#jeton":                           "https://cloud.example.org/…",
		"http://a@b@hote.example:8080/x":                             "http://hote.example:8080/x",
		"hote.lan:443":                                               "hote.lan:443",
		"192.168.1.1":                                                "192.168.1.1",
		"https://cloud.example.org/":                                 "https://cloud.example.org/",
	} {
		if got := essais.CibleSansSecret(cible); got != vue {
			t.Errorf("%s → %s, attendu %s", cible, got, vue)
		}
	}
	b := nouveauBanc(t)
	admin, _ := b.premierAdmin("admin", mdpAdmin)
	if err := flotte.EnregistrerSondes(context.Background(), b.c.db, []essais.Sonde{
		{Nom: "Nextcloud", Type: essais.HTTP, Cible: "https://lecteur:motdepasse@cloud.example.org/status?token=SECRETJETON", Depuis: "serveur"},
	}, "test", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	lea := b.connecterLecture(t)
	for _, chemin := range []string{"/probes", "/probes/Nextcloud"} {
		code, corps, _ := b.get(lea, chemin)
		if code != http.StatusOK || !strings.Contains(corps, "cloud.example.org") {
			t.Errorf("%s (lecture) : %d, cible absente", chemin, code)
		}
		if strings.Contains(corps, "motdepasse") || strings.Contains(corps, "SECRETJETON") {
			t.Errorf("%s (lecture) : identifiants ou jeton visibles", chemin)
		}
		if _, corps, _ := b.get(admin, chemin); !strings.Contains(corps, "SECRETJETON") {
			t.Errorf("%s (admin) : cible complète absente", chemin)
		}
	}
}

// Point 8 : majuscule et minuscule par caractère, coupure sans casser un
// caractère.
func TestRevue1012UTF8(t *testing.T) {
	if got := minusculeDebut("État du certificat"); got != "état du certificat" {
		t.Errorf("minusculeDebut : %q", got)
	}
	if got := majusculeDebut("été"); got != "Été" {
		t.Errorf("majusculeDebut : %q", got)
	}
	if got := couperUTF8(strings.Repeat("a", 99)+"é", 100); got != strings.Repeat("a", 99) {
		t.Errorf("couperUTF8 : %q", got)
	}
}
