// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"encoding/csv"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/servicesmetier"
)

// Les cinq points de SPEC § 573 : application dont une machine est supprimée,
// exports pour un tableur, page introuvable, serveur absent à l'envoi, valeurs
// par défaut de l'IPAM.

func TestApplicationMachineSupprimee(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "nas")
	cl, _ := b.premierAdmin("admin", "un mot de passe long 1")
	enregistrer := func(cs ...servicesmetier.Composant) {
		t.Helper()
		if err := servicesmetier.Enregistrer(t.Context(), b.c.db, []servicesmetier.Service{{Nom: "Photos", Composants: cs}}, "test", "", b.h.maintenant()); err != nil {
			t.Fatal(err)
		}
	}
	page := func(u string) string {
		t.Helper()
		code, corps, _ := b.get(cl, u)
		if code != http.StatusOK {
			t.Fatal(u, code)
		}
		return corps
	}
	enregistrer(servicesmetier.Composant{Sorte: servicesmetier.Machine, Nom: "nas", Cle: true})
	pageContient(t, page("/applications/Photos"), []string{`href="/machines/nas"`}, []string{"Machine supprimée"})
	enregistrer(servicesmetier.Composant{Sorte: servicesmetier.Machine, Nom: "nas"}, servicesmetier.Composant{Sorte: servicesmetier.Machine, Nom: "vieux", Cle: true})
	for _, u := range []string{"/applications", "/applications/Photos"} {
		pageContient(t, page(u), []string{"Machine supprimée", "Dégradée", "à retirer de l"}, []string{`href="/machines/vieux"`})
	}
	pageContient(t, page("/applications?modifier=Photos"), []string{"machine supprimée : à décocher"}, nil)
}

// Un seul format pour tous les exports : aucun fichier CSV écrit à part.
func TestExportsTableur(t *testing.T) {
	fichiersGo, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range fichiersGo {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		brut, err := os.ReadFile(f) // #nosec G304 -- fichiers de ce dossier
		if err != nil {
			t.Fatal(err)
		}
		s := string(brut)
		if f != "export_tableur.go" && f != "schema_export.go" && strings.Contains(s, "csv.NewWriter") {
			t.Errorf("%s : export CSV sans csvTableur (séparateur, accents)", f)
		}
		if strings.Contains(s, "http.NotFound(q.w") {
			t.Errorf("%s : page 404 nue ; prendre c.introuvable ou c.fonctionAbsente", f)
		}
	}
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "nas")
	cl, _ := b.premierAdmin("admin", "un mot de passe long 1")
	for u, debut := range map[string][]string{
		"/audit.csv?periode=tout": {"Date", "Qui", "Adresse IP", "Catégorie"},
		"/inventory?format=csv":   {"Machine", "Site", "Fabricant"},
	} {
		code, corps, h := b.get(cl, u)
		if code != http.StatusOK || h.Get("Cache-Control") != "no-store" || !strings.HasPrefix(h.Get("Content-Disposition"), `attachment; filename="mirador-`) {
			t.Fatal(u, code, h)
		}
		if !strings.HasPrefix(corps, "\ufeff") || strings.Count(corps, "\ufeff") != 1 {
			t.Errorf("%s : marque des accents", u)
		}
		r := csv.NewReader(strings.NewReader(strings.TrimPrefix(corps, "\ufeff")))
		r.Comma = ';'
		l, err := r.ReadAll() // refuse une ligne qui n'a pas le même nombre de colonnes
		if err != nil || len(l) < 1 {
			t.Fatal(u, len(l), err)
		}
		if got := strings.Join(l[0][:len(debut)], ";"); got != strings.Join(debut, ";") {
			t.Errorf("%s : titres %q", u, got)
		}
	}
	if a, e := nombreTableur(i18n.FR, 18.54, 1), nombreTableur(i18n.EN, 18.54, 1); a != "18,5" || e != "18.5" {
		t.Error(a, e)
	}
}

func TestPageIntrouvable573(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "nas")
	cl, _ := b.premierAdmin("admin", "un mot de passe long 1")
	for u, veut := range map[string]string{
		"/machines/nas/detail/rien":     `<a href="/machines/nas">Retour à la machine</a>`,
		"/machines/inconnue/detail/cpu": "a été supprimé ou renommé",
		"/dashboards/rien/export":       "a été supprimé ou renommé",
		"/deliveries/999999":            "a été supprimé ou renommé",
	} {
		code, corps, _ := b.get(cl, u)
		if code != http.StatusNotFound {
			t.Error(u, code)
		}
		pageContient(t, corps, []string{"<h1 data-page-introuvable>", veut, `href="/"`}, []string{"404 page not found"})
	}
	// Un script reçoit une ligne, pas la page entière.
	req, _ := http.NewRequest(http.MethodGet, b.srv.URL+"/machines/nas/detail/rien", nil)
	req.Header.Set("X-Requested-With", "mirador")
	rep, err := cl.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer rep.Body.Close()
	if rep.StatusCode != http.StatusNotFound || rep.ContentLength > 200 {
		t.Error("réponse au script", rep.StatusCode, rep.ContentLength)
	}
}

// Le fichier demandé avant l'envoi existe, et répond sans session ni contenu.
func TestServeurAbsent(t *testing.T) {
	brut, err := fs.ReadFile(fichiers, dossierPartiesJS+"/38-server-away.js")
	if err != nil {
		t.Fatal(err)
	}
	js := string(brut)
	const essai = "/static/icones/icone-192.png"
	for _, x := range []string{`"` + essai + `"`, `method: "HEAD"`, `cache: "no-store"`, "[404, 502, 503, 504]"} {
		if !strings.Contains(js, x) {
			t.Errorf("38-server-away.js : %q absent", x)
		}
	}
	if statiques[essai] == nil {
		t.Fatal(essai, "n'existe plus : aucun formulaire ne partirait")
	}
	if garde, _ := fs.ReadFile(fichiers, dossierPartiesJS+"/39-changed-meanwhile.js"); !strings.Contains(string(garde), "outils.prevenirAbsent(") {
		t.Error("formulaires gardés : serveur absent pas vérifié")
	}
	b := nouveauBanc(t)
	req, _ := http.NewRequest(http.MethodHead, b.srv.URL+essai, nil)
	rep, err := b.client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = rep.Body.Close()
	if rep.StatusCode != http.StatusOK {
		t.Error(rep.StatusCode)
	}
}

func TestIpamDefautConfirme(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", "un mot de passe long 1")
	code, corps, _ := b.get(cl, "/settings/ipam")
	if code != http.StatusOK || !strings.Contains(corps, `value="defaut" class="secondaire" formnovalidate data-confirmer="Remettre les valeurs par défaut ?`) {
		t.Error("« Valeurs par défaut » sans confirmation", code)
	}
}

// Raisons d'une mise à jour ratée écrites par l'agent : lisibles en anglais.
func TestMajEchecEnAnglais(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "nas")
	b.executer(t, `UPDATE machines SET maj_echec = '0.6.3 : serveur injoignable après la mise à jour' WHERE nom = 'nas'`)
	cl, _ := b.premierAdmin("admin", "un mot de passe long 1")
	b.post(cl, "/account/language", url.Values{"csrf": {b.csrf(cl, "/account")}, "langue": {"en"}, "retour": {"/"}})
	for _, u := range []string{"/machines/nas", "/machines", "/"} {
		if _, corps, _ := b.get(cl, u); strings.Contains(corps, "injoignable après la mise") {
			t.Errorf("%s : raison restée en français", u)
		}
	}
	for _, x := range []string{"0.6.3 : le nouvel agent ne démarre pas", "0.6.3 : le nouveau collecteur ne démarre pas"} {
		if v := i18n.Message(i18n.EN, x); !strings.Contains(v, "does not start") {
			t.Error(x, "→", v)
		}
	}
}
