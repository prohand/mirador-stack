// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/dnspublic"
	"mirador-stack/internal/server/imagesdocker"
	"mirador-stack/internal/server/malveillants"
	"mirador-stack/internal/server/pangolin"
	"mirador-stack/internal/server/portsinternet"
	"mirador-stack/internal/server/secrets"
	"mirador-stack/internal/server/transparence"
)

// Services ajoutés en décembre (SPEC § 414) : pas utilisés, en marche, en panne.
func TestSanteServicesRecents(t *testing.T) {
	b := nouveauBanc(t)
	cl, secret := b.premierAdmin("admin", mdpAdmin)
	m := b.h.maintenant()
	b.c.opt.Debut = m.Add(-24 * time.Hour)
	noms := []string{"Proxmox Backup Server", "Bases de données", "Messagerie (mailcow, Stalwart)", "Rapports DMARC et TLS", "Tunnels Pangolin", "DNS de vos domaines et listes noires",
		"Ports vus d'Internet", "Certificats créés pour vos domaines", "Versions des images Docker", "Adresses malveillantes connues"}
	eteints := func(quand string) {
		t.Helper()
		ls := b.c.lignesRecentes(t.Context(), m)
		for _, n := range noms {
			if l := ligneNommee(t, ls, n); l.Etat != "eteint" || l.Sous == "" || l.Alerte != "" {
				t.Errorf("%s : %+v", quand, l)
			}
		}
	}
	eteints("sans service")

	panne := false
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if panne {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = io.WriteString(w, `{"data":{"sites":[{"siteId":1,"name":"Bureau","type":"newt","online":true}],"pagination":{"total":1}}}`)
	}))
	defer srv.Close()
	b.messagerie(t, srv)
	pg := &pangolin.Suivi{DB: b.c.db, Cle: cleTest, Journal: b.c.journal, HTTP: srv.Client()}
	mal := &malveillants.Liste{Dossier: t.TempDir(), Journal: b.c.journal}
	b.c.opt.Pangolin, b.c.opt.Malveillants = pg, mal
	b.c.opt.DNSPublic, b.c.opt.PortsInternet = &dnspublic.Suivi{DB: b.c.db}, &portsinternet.Suivi{DB: b.c.db}
	b.c.opt.Certificats, b.c.opt.Images = &transparence.Suivi{DB: b.c.db}, &imagesdocker.Suivi{DB: b.c.db}
	eteints("rien de réglé")

	regler := func(cle string, v any) {
		t.Helper()
		brut, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := b.c.db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le) VALUES (?, ?, 0) ON CONFLICT(cle) DO UPDATE SET valeur = excluded.valeur`, cle, string(brut)); err != nil {
			t.Fatal(err)
		}
	}
	cle, err := secrets.Chiffrer(cleTest, pangolin.UsageCle("a1"), "id.secret-essai")
	if err != nil {
		t.Fatal(err)
	}
	regler(pangolin.CleReglage, []pangolin.Reglage{{ID: "a1", Nom: "vps", Adresse: srv.URL, Org: "maison", Cle: cle}})
	if err := pg.Synchroniser(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := pg.Tour(t.Context(), m); err != nil {
		t.Fatal(err)
	}
	i := lireInterface(t.Context(), b.c.db)
	i.Certificats, i.ImagesDocker, i.Malveillants = true, true, true
	regler("interface", i)
	regler(portsinternet.CleReglage(), []string{"203.0.113.5"})
	il := func(d time.Duration) int64 { return m.Add(-d).Unix() }
	regler("ports_internet.resultats", map[string]portsinternet.Resultat{"203.0.113.5": {Le: il(time.Hour), Complet: il(time.Hour)}})
	regler("dns_public.resultats", dnspublic.Resultats{Le: il(time.Hour), Domaines: map[string]dnspublic.Domaine{"example.org": {}}})
	regler("transparence.resultats", map[string]transparence.Domaine{"example.org": {Le: il(time.Hour), Essai: il(time.Hour)}})
	// Une image construite chez vous n'est pas une panne et ne compte pas.
	regler("images.resultats", map[string]any{"nginx:1": map[string]any{"le": il(time.Hour), "essai": il(time.Hour)},
		"perso:1": map[string]any{"essai": il(time.Hour), "erreur": "pas publique, ou construite chez vous"}})

	ls := b.c.lignesRecentes(t.Context(), m)
	for _, n := range noms[4:] {
		if l := ligneNommee(t, ls, n); l.Etat != "ok" || l.Alerte != "" || len(l.Chiffres) == 0 {
			t.Errorf("en marche : %+v", l)
		}
	}
	if l := ligneNommee(t, ls, "Versions des images Docker"); l.Chiffres[0].Valeur != "1" {
		t.Errorf("images : %+v", l)
	}

	// Tout en panne. Un seul essai raté de Pangolin ne compte pas.
	panne = true
	_ = pg.Tour(t.Context(), m.Add(2*time.Minute))
	if l := b.c.lignePangolin(m.Add(2 * time.Minute)); l.Etat != "ok" {
		t.Errorf("un essai raté : %+v", l)
	}
	tard := m.Add(72 * time.Hour)
	regler("ports_internet.resultats", map[string]portsinternet.Resultat{"203.0.113.5": {Le: tard.Unix(), Complet: il(time.Hour), Erreur: "réseau injoignable"}})
	regler("transparence.resultats", map[string]transparence.Domaine{"example.org": {Le: il(time.Hour), Essai: tard.Unix(), Erreur: "Cert Spotter répond 500"}})
	regler("images.resultats", map[string]any{"nginx:1": map[string]any{"le": il(time.Hour), "essai": tard.Unix(), "erreur": "le registre répond 500"}})
	ls = b.c.lignesRecentes(t.Context(), tard)
	for n, morceau := range map[string]string{"Tunnels Pangolin": "vps ne répond pas : ", "DNS de vos domaines et listes noires": "plus de vérification depuis",
		"Ports vus d'Internet": "réseau injoignable", "Certificats créés pour vos domaines": "Cert Spotter", "Versions des images Docker": "registre"} {
		if l := ligneNommee(t, ls, n); l.Etat != "attention" || !strings.Contains(l.Alerte, morceau) {
			t.Errorf("en panne : %+v", l)
		}
	}
	regler("dns_public.resultats", dnspublic.Resultats{Le: tard.Unix(), Adresses: map[string]dnspublic.Adresse{"203.0.113.5": {}}, Muettes: make([]string, len(dnspublic.ListesNoires))})
	if l := b.c.ligneDNS(t.Context(), tard); l.Etat != "attention" {
		t.Errorf("listes noires muettes : %+v", l)
	}
	if _, err := b.c.db.Exec(`UPDATE reglages SET valeur = '{' WHERE cle = 'images.resultats'`); err != nil {
		t.Fatal(err)
	}
	if l := b.c.ligneImages(t.Context(), tard); l.Etat != "attention" || l.Alerte != "état illisible dans la base" {
		t.Errorf("illisible : %+v", l)
	}

	// Page entière, puis en anglais.
	_, corps, _ := b.get(cl, "/mirador-health")
	for _, n := range noms {
		if !strings.Contains(corps, strings.ReplaceAll(n, "'", "&#39;")) {
			t.Errorf("page : %q absent", n)
		}
	}
	// Premier silence d'une adresse : à confirmer, pas une panne (SPEC § 416).
	regler("ports_internet.resultats", map[string]portsinternet.Resultat{"203.0.113.5": {Le: tard.Unix(), Muet: tard.Unix(), Erreur: "aucune réponse : nouvel essai dans une heure"}})
	if l := b.c.lignePorts(t.Context(), tard); l.Etat != "ok" || l.Alerte != "" || !strings.Contains(l.Sous, "un second") {
		t.Errorf("premier silence : %+v", l)
	}

	// Compte « lecture » : l'état, sans nom, ni adresse, ni erreur (SPEC § 415).
	_ = pg.Tour(t.Context(), m.Add(time.Hour))
	b.h.avancer(72 * time.Hour)
	cl = b.connecter("admin", mdpAdmin, secret)
	lea := b.connecterLecture(t)
	_, admin, _ := b.get(cl, "/mirador-health")
	pageContient(t, admin, []string{"vps ne répond pas", `href="/tunnels"`}, []string{detailReserve})
	code, lecteur, _ := b.get(lea, "/mirador-health")
	if code != http.StatusOK {
		t.Fatal(code)
	}
	pageContient(t, lecteur, []string{"Tunnels Pangolin", detailReserve}, []string{"vps ne répond pas", "réseau injoignable", `href="/tunnels"`, `href="/mail`, `href="/cybersecurity`})

	d := donneesSante{Cartes: []carteSante{{Lignes: ls}}}
	traduireSante(i18n.EN, &d)
	for _, l := range d.Cartes[0].Lignes {
		for _, s := range []string{l.Nom, l.Sous, l.LienTexte, strings.SplitN(l.Alerte, ":", 2)[0]} {
			if strings.ContainsAny(s, "éèàê") {
				t.Errorf("pas traduit : %q", s)
			}
		}
	}
}

func TestLecturesServeurs(t *testing.T) {
	m := time.Unix(1_800_000_000, 0)
	var l ligneSante
	lectures(&l, []lectureServeur{{"a", "refus", m.Add(-time.Hour)}, {"b", "", m}, {"c", "refus", time.Time{}}}, m)
	if l.Etat != "attention" || l.Alerte != "ne répondent pas : a · c" || l.Chiffres[0].Valeur != "3" || !strings.HasPrefix(l.Chiffres[1].Valeur, "1 h") {
		t.Errorf("%+v", l)
	}
}

// Toutes les bases de la messagerie sont comptées, pas les copies d'un sous-dossier.
func TestTailleBase(t *testing.T) {
	d := t.TempDir()
	if err := os.Mkdir(filepath.Join(d, "mail-x.db"), 0o700); err != nil {
		t.Fatal(err)
	}
	for nom, n := range map[string]int{"mirador.db": 1, "mirador.db-wal": 2, "flux.db": 4, "mail-a1.db": 8, "mail-a1.db-wal": 16, "mail-rapports.db": 32, "autre.db": 64, "mail-a1.db-shm": 128} {
		if err := os.WriteFile(filepath.Join(d, nom), make([]byte, n), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if tailleBase(d) != 63 || tailleMail(d) != 56 || tailleBase(filepath.Join(d, "rien")) != 0 {
		t.Error(tailleBase(d), tailleMail(d))
	}
}

// Proxmox Backup Server et bases de données (SPEC § 421) : comptés dès qu'un
// agent ou un collecteur les lit, nommés quand plus rien n'arrive.
func TestSantePBSEtBases(t *testing.T) {
	// Un point toutes les 30 s pendant 25 h ; coupe : passages manquants à la fin.
	jusqua := func(v float64, coupe int) func(int) float64 {
		return func(k int) float64 {
			if k > 25*120-coupe {
				return math.NaN()
			}
			return v
		}
	}
	for _, x := range []struct {
		quoi  string
		coupe int
		etat  string
	}{{"en marche", 0, "ok"}, {"muet depuis 2 h", 240, "attention"}, {"retiré", 25*120 - 10, "eteint"}} {
		t.Run(x.quoi, func(t *testing.T) {
			b := nouveauBanc(t)
			place := func(ds string) serieTest {
				return serieTest{[]string{"__name__", "mirador_pbs_datastore_octets", "instance", "pbs1", "datastore", ds, "type", "total"}, jusqua(1<<40, x.coupe)}
			}
			b.metriquesSimulees(t, []serieTest{place("local"), place("s3"),
				{[]string{"__name__", "pg_up", "instance", "sql1", "job", "postgres"}, jusqua(1, x.coupe)}})
			for nom, l := range map[string]ligneSante{"pbs1": b.c.lignePBS(t.Context(), b.h.maintenant()), "sql1": b.c.ligneBases(t.Context(), b.h.maintenant())} {
				if l.Etat != x.etat || (x.etat == "attention") != strings.Contains(l.Alerte, nom) || x.etat != "eteint" && l.Chiffres[0].Valeur != "1" {
					t.Errorf("%s : %+v", nom, l)
				}
			}
		})
	}
}
