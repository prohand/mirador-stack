// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"bufio"
	"io/fs"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/annonces"
	"mirador-stack/internal/server/auth"
)

// suivreFlux : événements du flux /changes, « nom données » par ligne.
func (b *banc) suivreFlux(t *testing.T, c *http.Client) (*http.Response, chan string) {
	t.Helper()
	resp, err := c.Get(b.srv.URL + cheminVivant)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	evs := make(chan string, 20)
	go func() {
		defer close(evs)
		lu, ev := bufio.NewScanner(resp.Body), ""
		for lu.Scan() {
			if v, ok := strings.CutPrefix(lu.Text(), "event: "); ok {
				ev = v
			} else if v, ok := strings.CutPrefix(lu.Text(), "data: "); ok {
				evs <- strings.TrimSpace(ev + " " + v)
			}
		}
	}()
	return resp, evs
}

func attendreFlux(t *testing.T, evs chan string, voulu string) {
	t.Helper()
	select {
	case e := <-evs:
		if e != voulu {
			t.Fatalf("reçu %q, attendu %q", e, voulu)
		}
	case <-time.After(6 * time.Second):
		t.Fatalf("%q pas reçu", voulu)
	}
}

func rienRecu(t *testing.T, evs chan string, d time.Duration) {
	t.Helper()
	select {
	case e := <-evs:
		t.Fatalf("reçu %q, rien attendu", e)
	case <-time.After(d):
	}
}

// SPEC § 524 : la page est prévenue du sujet, jamais du contenu ; un compte
// limité ne sait rien des autres machines.
func TestFluxVivant(t *testing.T) {
	b := nouveauBanc(t)
	b.c.opt.Annonces = annonces.Nouveau()
	b.machinesApprouvees(t, "nas", "web")
	if code, _, _ := b.get(b.client(), cheminVivant); code == http.StatusOK {
		t.Fatal("flux sans connexion")
	}
	c, _ := b.premierAdmin("admin", mdpAdmin)
	csrf := b.csrf(c, "/settings")
	resp, evs := b.suivreFlux(t, c)
	if h := resp.Header; h.Get("Content-Type") != "text/event-stream; charset=utf-8" || h.Get("X-Accel-Buffering") != "no" {
		t.Errorf("en-têtes : %v", h)
	}
	attendreFlux(t, evs, "ouvert")
	b.c.opt.Annonces.Dire(annonces.Alertes, "nas")
	attendreFlux(t, evs, "change alertes")
	// Rafale : une seule annonce, 2 s après la précédente.
	debut := time.Now()
	for range 50 {
		b.c.opt.Annonces.Dire(annonces.Sondes, "")
		b.c.opt.Annonces.Dire(annonces.Machines, "web")
	}
	attendreFlux(t, evs, "change sondes machines")
	if d := time.Since(debut); d < rythmeVivant-300*time.Millisecond {
		t.Errorf("rafale annoncée au bout de %v", d)
	}
	rienRecu(t, evs, 100*time.Millisecond)
	// Une action dans l'interface prévient les autres pages.
	b.post(c, "/preferences", url.Values{"csrf": {csrf}, "theme": {"sombre"}})
	attendreFlux(t, evs, "change "+annonces.Tout.String())
	resp.Body.Close()
	for i := 0; i < 100 && b.c.nbVivant.Load() != 0; i++ {
		time.Sleep(20 * time.Millisecond)
	}
	if n := b.c.nbVivant.Load(); n != 0 {
		t.Errorf("%d flux encore comptés après la fermeture", n)
	}
}

func TestFluxVivantCompteLimite(t *testing.T) {
	b := nouveauBanc(t)
	b.c.opt.Annonces = annonces.Nouveau()
	c := b.compteLimite()
	const vue, cachee = "web1", "db-secret"
	for nom, groupe := range map[string]string{vue: "web", cachee: "bdd"} {
		if _, err := b.db.Exec(`INSERT INTO machines(nom, statut, type, site, groupe, cree_le) VALUES (?, 'approuvee', 'agent', 'paris', ?, 1)`, nom, groupe); err != nil {
			t.Fatal(err)
		}
	}
	_, evs := b.suivreFlux(t, c)
	attendreFlux(t, evs, "ouvert")
	b.c.opt.Annonces.Dire(annonces.Alertes, cachee)
	b.c.opt.Annonces.Dire(annonces.Tout, "")
	rienRecu(t, evs, 300*time.Millisecond)
	b.c.opt.Annonces.Dire(annonces.Alertes, vue)
	attendreFlux(t, evs, "change alertes")
}

// Trop d'onglets d'un compte : refusés, la page garde son rythme habituel.
func TestFluxVivantPlaces(t *testing.T) {
	b := nouveauBanc(t)
	b.c.opt.Annonces = annonces.Nouveau()
	c, _ := b.premierAdmin("admin", mdpAdmin)
	for range maxFluxVivant / 4 {
		_, evs := b.suivreFlux(t, c)
		attendreFlux(t, evs, "ouvert")
	}
	if code, _, _ := b.get(c, cheminVivant); code != http.StatusTooManyRequests {
		t.Errorf("un onglet de trop : %d", code)
	}
}

// Une page redemandée en fond n'est pas une activité (la session finit à
// l'heure) et ne prend pas le message destiné à la vraie page.
func TestPageDeFond(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	b.get(c, "/probes")
	s := b.sessionDuClient(c)
	vue := s.Vue
	b.c.sessions.Modifier(s.Empreinte, func(s *auth.Session) { s.Flash = "réglage enregistré" })
	b.h.avancer(3 * time.Minute)
	if _, corps := b.getAvec(c, "/probes", enteteFond, "1"); strings.Contains(string(corps), "églage enregistré") {
		t.Error("message pris par la page de fond")
	}
	if s = b.sessionDuClient(c); !s.Vue.Equal(vue) {
		t.Errorf("session prolongée : %v au lieu de %v", s.Vue, vue)
	}
	if _, corps, _ := b.get(c, "/probes"); !strings.Contains(corps, "églage enregistré") {
		t.Error("message perdu pour la vraie page")
	}
}

// Chaque bloc data-vivant porte des sujets connus et de quoi se recharger.
func TestBlocsVivants(t *testing.T) {
	connus := strings.Fields(annonces.Tout.String())
	re := regexp.MustCompile(`<[a-z]+[^<>]*data-vivant="([^"]*)"[^<>]*`)
	reID := regexp.MustCompile(` id="([a-z-]+(?:\{\{\.ID\}\})?)"`)
	nb := 0
	pages, err := fs.Glob(fichiers, "gabarits/pages/*.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range pages {
		b, _ := fs.ReadFile(fichiers, p)
		vus := map[string]bool{}
		for _, m := range re.FindAllStringSubmatch(string(b), -1) {
			nb++
			for _, s := range strings.Fields(m[1]) {
				if !slices.Contains(connus, s) {
					t.Errorf("%s : sujet inconnu %q", p, s)
				}
			}
			if strings.Contains(m[0], "data-rafraichir=") {
				continue
			}
			id := reID.FindStringSubmatch(m[0])
			if id == nil {
				t.Errorf("%s : bloc vivant sans id : %s", p, m[0])
				continue
			}
			if vus[id[1]] {
				t.Errorf("%s : id %q en double", p, id[1])
			}
			vus[id[1]] = true
		}
	}
	if nb < 40 {
		t.Errorf("%d blocs vivants trouvés", nb)
	}
}
