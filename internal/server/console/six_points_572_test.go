// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"mirador-stack/internal/server/ipam"
)

// Les six points de SPEC § 572 : modification à deux, tableaux proposés,
// compte limité, cases sans mesure, serveur sans machine, IPAM éteint.

// sansGarde : formulaires remplis par le serveur qui n'ont pas besoin de
// data-garde, page par page : leur nombre, et pourquoi.
var sansGarde = map[string]struct {
	n      int
	raison string
}{
	"agents":           {1, "retrait"},
	"assistant":        {1, "premier démarrage"},
	"compte":           {3, "son propre compte"},
	"crowdsec":         {2, "adresse libérée, alerte effacée"},
	"cyber":            {2, "adresse bloquée, clé nommée"},
	"domaines":         {1, "domaines ajoutés"},
	"export":           {1, "fichier envoyé"},
	"flux":             {1, "plage ajoutée"},
	"ipam":             {1, "réseau créé"},
	"logs":             {1, "son propre compte"},
	"machine-apercu":   {1, "suppression"},
	"machine":          {4, "source, adresse ou ligne ajoutée"},
	"machines-ajouter": {1, "jeton créé"},
	"mail":             {7, "action sur une adresse"},
	"maj-serveur":      {1, "version à installer"},
	"maj":              {2, "version à prendre, essai"},
	"modeles":          {1, "services ajoutés"},
	"olvid-installer":  {1, "installation"},
	"panneau-modifier": {1, "empreinte vérifiée par le serveur"},
	"tableau-modifier": {2, "empreinte vérifiée par le serveur"},
	"regle-nouvelle":   {1, "création"},
	"regle-sauf":       {1, "machines ajoutées"},
	"regles-importer":  {1, "fichier envoyé"},
	"reprise":          {1, "une étape à la fois"},
	"sauvegardes-vue":  {2, "date notée"},
	"sites":            {1, "nom changé"},
	"taches-ajouter":   {1, "création"},
	"webhook_entrant":  {1, "création"},
	"morceaux":         {1, "adresse bannie"},
}

// Tout formulaire qui remplace une fiche existante porte data-garde ; les
// autres sont comptés et nommés ici.
func TestFormulairesGardes(t *testing.T) {
	pages := gabaritsPages(t)
	b, err := fs.ReadFile(fichiers, "gabarits/morceaux.html")
	if err != nil {
		t.Fatal(err)
	}
	pages["gabarits/pages/morceaux.html"] = string(b)
	reForm := regexp.MustCompile(`(?s)<form method="post"([^>]*)>(.*?)</form>`)
	reCache := regexp.MustCompile(`<input[^>]*type="hidden"[^>]*>`)
	reRempli := regexp.MustCompile(`<(?:input|select|textarea)\b[^>]*\bname="[^"]*"(?:[^>]*value="\{\{|[^>]*checked)|<textarea[^>]*>[^<]|\{\{if[^}]*\}\} selected`)
	gardes, sans := 0, map[string]int{}
	for nom, s := range pages {
		court := strings.TrimSuffix(strings.TrimPrefix(nom, "gabarits/pages/"), ".html")
		for _, m := range reForm.FindAllStringSubmatch(s, -1) {
			if strings.Contains(m[1], "data-garde") {
				gardes++
				continue
			}
			if reRempli.MatchString(reCache.ReplaceAllString(m[2], "")) {
				sans[court]++
			}
		}
		if veut := sansGarde[court]; sans[court] != veut.n {
			t.Errorf("%s : %d formulaire(s) sans data-garde, %d attendu(s) (%s) : à garder, ou à compter dans sansGarde", court, sans[court], veut.n, veut.raison)
		}
	}
	if gardes < 75 {
		t.Errorf("%d formulaires gardés, au moins 75 attendus", gardes)
	}
}

// La relecture passe avant la demande de code et le double envoi, et ne garde
// aucun secret dans l'onglet.
func TestScriptGarde(t *testing.T) {
	b, err := fs.ReadFile(fichiers, dossierPartiesJS+"/38-changed-meanwhile.js")
	if err != nil {
		t.Fatal(err)
	}
	js := string(b)
	for _, x := range []string{"e.stopImmediatePropagation();", "}, true);", `"X-Mirador-Fond": "1"`, "outils.permis(x.c)", "password|file"} {
		if !strings.Contains(js, x) {
			t.Errorf("38-changed-meanwhile.js : %q absent", x)
		}
	}
	if strings.Contains(js, "innerHTML") || strings.Contains(js, "localStorage") {
		t.Error("38-changed-meanwhile.js : valeur d'une fiche écrite en HTML, ou gardée")
	}
}

// Page rendue par un envoi : marquée, sinon la saisie passerait pour la valeur
// du serveur.
func TestPageParEnvoi(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	if _, corps, _ := b.get(c, "/rules/new"); strings.Contains(corps, "data-par-envoi") {
		t.Error("page simplement ouverte : marquée comme rendue par un envoi")
	}
	code, corps, _ := b.post(c, "/rules/save", url.Values{"csrf": {b.csrf(c, "/rules/new")}, "nom": {"X"}, "expr": {"((("}})
	if !strings.Contains(corps, "<body") {
		t.Fatalf("règle refusée : %d, page attendue", code)
	}
	if !strings.Contains(corps, "data-par-envoi") {
		t.Error("page rendue par un envoi, pas marquée")
	}
}

// Un compte limité range son menu, son accueil et ses recherches ; rien d'autre.
func TestCompteLimitePreferences(t *testing.T) {
	b := nouveauBanc(t)
	lea := b.compteLimite()
	csrf := b.csrf(lea, "/account")
	for _, x := range []struct{ chemin, corps string }{
		{"/account/menu", `{"mode":"ordi","caches":["regles"]}`},
		{"/account/home", `{"mode":"ordi","ordre":["machines","tuiles"],"caches":["alertes"]}`},
	} {
		r, _ := http.NewRequest(http.MethodPost, b.srv.URL+x.chemin, strings.NewReader(x.corps))
		r.Header.Set("X-CSRF", csrf)
		rep, err := lea.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		_ = rep.Body.Close()
		if rep.StatusCode != http.StatusNoContent {
			t.Errorf("%s par un compte limité : %d", x.chemin, rep.StatusCode)
		}
	}
	b.post(lea, "/logs/searches", url.Values{"csrf": {csrf}, "action": {"ajouter"}, "nom": {"Refus SSH"}, "requete": {"q=sshd&periode=1h"}})
	if _, corps, _ := b.get(lea, "/logs"); !strings.Contains(corps, "Refus SSH") {
		t.Error("recherche d'un compte limité pas enregistrée")
	}
	var n int
	if err := b.db.QueryRow(`SELECT COUNT(*) FROM recherches_logs r JOIN utilisateurs u ON u.id = r.utilisateur_id WHERE u.nom <> 'lea'`).Scan(&n); err != nil || n != 0 {
		t.Errorf("recherche écrite chez un autre compte : %d, %v", n, err)
	}
	if code, _, _ := b.post(lea, "/settings/interface", url.Values{"csrf": {csrf}}); code != http.StatusForbidden {
		t.Errorf("réglages ouverts à un compte limité : %d", code)
	}
}

// Serveur sans machine : aucune phrase ne dit que tout va bien.
func TestTextesSansMachine(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	for chemin, veut := range map[string]string{"/": "Aucune machine pour l", "/backups": "aucune machine pour l",
		"/?vue=ruche": "Aucune machine pour l", "/?vue=ruche&ruche=sondes": "Aucune sonde pour l"} {
		_, corps, _ := b.get(c, chemin)
		if !strings.Contains(corps, veut) {
			t.Errorf("%s : %q absent", chemin, veut)
		}
		for _, faux := range []string{"outes répondent", "chaque machine en a une", "tout est à jour", "Rien à montrer ici"} {
			if strings.Contains(corps, faux) {
				t.Errorf("%s sans machine : « %s »", chemin, faux)
			}
		}
	}
}

// Un zéro calculé (« or vector(0) ») n'est pas une donnée reçue ; un vrai zéro
// en est une.
func TestZeroCalcule(t *testing.T) {
	b := nouveauBanc(t)
	parcLinux(b, t) // deux serveurs Linux, rien d'autre
	for _, nom := range []string{"serveurs-linux", "onduleur", "unifi", "certificats-tls"} {
		r, _ := b.c.calculerResume(context.Background(), tableauxDepart[nom], b.h.maintenant())
		if veut := nom == "serveurs-linux"; r.AvecDonnees != veut || (r.Etat != "") != veut {
			t.Errorf("%s : données %v, état « %s », chiffres %+v", nom, r.AvecDonnees, r.Etat, r.Chiffres)
		}
	}
	// Tableau ouvert sans mesure : un tiret, jamais une case blanche.
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	if _, corps, _ := b.get(cl, "/dashboards/onduleur"); !strings.Contains(corps, `class="chiffre sans-valeur"`) {
		t.Error("onduleur sans mesure : case sans tiret")
	}
}

// IPAM éteint : « Santé de Mirador » mène au réglage ; allumé, à la page.
func TestSanteIpamLien(t *testing.T) {
	b := nouveauBanc(t)
	for _, actif := range []bool{false, true} {
		r := ipam.Defaut()
		r.Actif = actif
		v, _ := json.Marshal(r)
		if _, err := b.db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le) VALUES (?, ?, 1) ON CONFLICT(cle) DO UPDATE SET valeur = excluded.valeur`, ipam.Cle, string(v)); err != nil {
			t.Fatal(err)
		}
		if l := b.c.ligneIpam(context.Background(), b.h.maintenant()); (l.Lien == "/ipam") != actif {
			t.Errorf("IPAM actif %v : lien %s", actif, l.Lien)
		}
	}
}
