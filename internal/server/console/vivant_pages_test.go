// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"bytes"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/tsdb"
	"golang.org/x/net/html"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/annonces"
	"mirador-stack/internal/server/sauvegarde"
)

// Dernières pages à jour toutes seules (SPEC § 527).

// blocsVivants : HTML intérieur de chaque bloc data-vivant de la page, par id.
// Un id en double ou un bloc dans un autre est une erreur : la page ne saurait
// plus lequel remplacer.
func blocsVivants(t *testing.T, page string) map[string]string {
	t.Helper()
	doc, err := html.Parse(strings.NewReader(page))
	if err != nil {
		t.Fatal(err)
	}
	l := map[string]string{}
	var suivre func(n *html.Node, dans string)
	suivre = func(n *html.Node, dans string) {
		if n.Type == html.ElementNode {
			var id string
			vivant := false
			for _, a := range n.Attr {
				switch a.Key {
				case "id":
					id = a.Val
				case "data-vivant":
					vivant = true
				}
			}
			if vivant {
				if _, vu := l[id]; vu || id == "" {
					t.Errorf("id %q en double ou vide", id)
				}
				if dans != "" {
					t.Errorf("bloc %q dans le bloc %q", id, dans)
				}
				dans = id
				var b strings.Builder
				for c := n.FirstChild; c != nil; c = c.NextSibling {
					_ = html.Render(&b, c)
				}
				l[id] = b.String()
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			suivre(c, dans)
		}
	}
	suivre(doc, "")
	return l
}

// La fiche d'une alerte reste ouverte pendant la panne : à la fin, l'état change
// et les boutons partent. Les blocs existent toujours, même vides : un bloc
// absent ne pourrait pas se remplir plus tard.
func TestFicheAlerteVivante(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	m := b.h.maintenant()
	r, err := b.db.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le) VALUES ('LinuxDisqueFaible',
		'{"alertname":"LinuxDisqueFaible","instance":"nas"}', 'warning', 'active', ?, ?)`, m.UnixMilli(), m.UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	id, _ := r.LastInsertId()
	lire := func() map[string]string {
		t.Helper()
		_, corps, _ := b.get(c, "/alerts/"+strconv.FormatInt(id, 10))
		l := blocsVivants(t, corps)
		for _, x := range []string{"alerte-titre", "alerte-suivi", "alerte-courbe", "alerte-actions"} {
			if _, ok := l[x]; !ok {
				t.Fatalf("bloc %q absent", x)
			}
		}
		return l
	}
	avant := lire()
	for bloc, voulu := range map[string]string{"alerte-titre": "Silence ▾", "alerte-suivi": "Condition vraie depuis", "alerte-actions": `name="duree_ack"`} {
		if !strings.Contains(avant[bloc], voulu) {
			t.Errorf("%s : %q absent", bloc, voulu)
		}
	}
	// Un champ de saisie dans le suivi arrêterait sa mise à jour.
	if strings.Contains(avant["alerte-suivi"], "<textarea") || strings.Contains(avant["alerte-suivi"], "<select") {
		t.Error("saisie dans le bloc de suivi")
	}
	if _, err := b.db.Exec(`UPDATE alertes SET etat = 'resolue', fin = ? WHERE id = ?`, m.Add(time.Minute).UnixMilli(), id); err != nil {
		t.Fatal(err)
	}
	apres := lire()
	if strings.Contains(apres["alerte-titre"], "Silence ▾") || strings.TrimSpace(apres["alerte-actions"]) != "" {
		t.Error("alerte finie : boutons encore là")
	}
	if apres["alerte-suivi"] == avant["alerte-suivi"] {
		t.Error("alerte finie : l'état n'a pas changé")
	}
}

func TestPagesVivantes(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	m := b.h.maintenant()
	b.machinesApprouvees(t, "pve1", "pve2")
	for i, nom := range []string{"pve1", "pve2"} { // deux machines d'un même site : un incident
		le := m.Add(-time.Hour + time.Duration(i)*time.Minute).UnixMilli()
		if _, err := b.db.Exec(`UPDATE machines SET site = 'maison' WHERE nom = ?`, nom); err != nil {
			t.Fatal(err)
		}
		if _, err := b.db.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le, resume) VALUES ('AgentMuet', ?, 'critical', 'active', ?, ?, '')`,
			`{"instance":"`+nom+`"}`, le, le); err != nil {
			t.Fatal(err)
		}
	}
	incs := b.c.incidentsDe(t.Context(), m.Add(-24*time.Hour), m)
	if len(incs) != 1 {
		t.Fatalf("%d incidents", len(incs))
	}
	for page, voulus := range map[string][]string{
		"/incidents/" + strconv.FormatInt(incs[0].ID, 10): {"incident-titre", "incident-duree", "incident-frise", "incident-alertes", "incident-logs", "incident-notes", "incident-journal"},
		"/tasks":            {"taches-bilan", "taches-suivies", "taches-detectees"},
		"/backups":          {"sauv-bilan", "sauv-liste", "sauv-chronologie", "sauv-couverture", "sauv-essais", "onglet-sauvegardes"},
		"/settings/backups": {"sauv-etat", "sauv-historique"},
		// SPEC § 530 et 531. Les blocs existent même vides.
		"/machines/pve1": {"machine-titre", "machine-muette", "vue-resume", "vue-materiel", "vue-gourmands", "machine-alertes",
			"machine-frise", "machine-changements", "onglet-vue", "onglet-activite", "onglet-reglages"},
		"/settings/certificates": {"certificats-collecteurs"},
		"/deadlines":             {"echeances-liste"},
		"/disks":                 {"disques-etat"},
		"/applications":          {"applis-resume", "applis-liste"},
		"/outages":               {"coupures-sites", "coupures-liste"},
	} {
		code, corps, _ := b.get(c, page)
		l := blocsVivants(t, corps)
		for _, x := range voulus {
			if _, ok := l[x]; !ok {
				t.Errorf("%s (%d) : bloc %q absent", page, code, x)
			}
		}
	}
}

// Une machine qui se tait pendant que sa fiche est ouverte : l'état du titre,
// le message et l'alerte changent ; les champs de saisie restent hors des blocs.
func TestFicheMachineVivante(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	b.machinesApprouvees(t, "pve1")
	m := b.h.maintenant()
	if _, err := alertes.Enregistrer(t.Context(), b.db, []alertes.Regle{{Nom: "AgentMuet", Groupe: "hote", Expr: "up == 0",
		Gravite: "critical", Active: true, Intervalle: alertes.Duree(time.Minute)}}, "test", m); err != nil {
		t.Fatal(err)
	}
	vue := func(le time.Time) {
		t.Helper()
		if _, err := b.db.Exec(`UPDATE machines SET vu_le = ? WHERE nom = 'pve1'`, le.Unix()); err != nil {
			t.Fatal(err)
		}
	}
	vides, err := tsdb.Open(t.TempDir(), nil, nil, tsdb.DefaultOptions(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = vides.Close() })
	lire := func() map[string]string {
		t.Helper()
		var err error // le moteur reprend les alertes écrites dans la base
		if b.c.opt.Alertes, err = alertes.Nouveau(t.Context(), alertes.Options{DB: b.db, Donnees: vides, Maintenant: b.h.maintenant}); err != nil {
			t.Fatal(err)
		}
		_, corps, _ := b.get(c, "/machines/pve1")
		return blocsVivants(t, corps)
	}
	vue(m)
	avant := lire()
	for id, bloc := range avant {
		for _, x := range []string{"<textarea", "<select", `type="text"`} {
			if strings.Contains(bloc, x) {
				t.Errorf("saisie %q dans le bloc %q : il ne suivrait plus", x, id)
			}
		}
	}
	if strings.TrimSpace(avant["machine-muette"]) != "" {
		t.Errorf("machine en ligne dite muette : %s", avant["machine-muette"])
	}
	vue(m.Add(-3 * time.Hour))
	if _, err := b.db.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le, resume) VALUES ('AgentMuet', '{"alertname":"AgentMuet","instance":"pve1"}', 'critical', 'active', ?, ?, '')`,
		m.UnixMilli(), m.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	apres := lire()
	for _, id := range []string{"machine-titre", "machine-muette", "machine-alertes", "onglet-activite", "vue-resume"} {
		if apres[id] == avant[id] {
			t.Errorf("bloc %q inchangé après la panne", id)
		}
	}
}

// SPEC § 532 : chaque état d'une copie distante est dit, en français et en anglais.
func TestCopiesDistantesAffichees(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	r := sauvegarde.ReglagesDefaut()
	r.S3 = &sauvegarde.S3{Adresse: "https://s3.exemple.org", Region: "fr", Seau: "copies", CleAcces: "A", Secret: "x"}
	r, err := sauvegarde.PreparerSecrets(r, sauvegarde.Reglages{}, bytes.Repeat([]byte{1}, 32))
	if err != nil {
		t.Fatal(err)
	}
	if err := sauvegarde.EcrireReglages(t.Context(), b.db, r, "test", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	le := strconv.FormatInt(b.h.maintenant().Unix(), 10)
	for etat, voulu := range map[string]string{
		`{}`:                          "relue après la prochaine sauvegarde",
		`{"le":` + le + `}`:           "copie bonne",
		`{"empechee":"refus"}`:        "le droit d&#39;écrire",
		`{"empechee":"reseau"}`:       "Dernier essai interrompu",
		`{"le":1,"erreur":"trouée"}`:  "copie abîmée",
		`{"le":1,"empechee":"refus"}`: "copie supprimée",
	} {
		if _, err := b.db.Exec(`INSERT OR REPLACE INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES ('sauvegarde_relecture_distante', ?, 0, 'test')`,
			`{"s3 copies":`+etat+`}`); err != nil {
			t.Fatal(err)
		}
		_, corps, _ := b.get(c, "/settings/backups")
		if bloc := blocsVivants(t, corps)["sauv-etat"]; !strings.Contains(bloc, "Copie s3 copies") || !strings.Contains(html.UnescapeString(bloc), html.UnescapeString(voulu)) {
			t.Errorf("%s : %q absent", etat, voulu)
		}
	}
}

// Un signal curl prévient les pages ouvertes : la tâche passe à « réussie »
// sans attendre la minute.
func TestPingPrevient(t *testing.T) {
	b := nouveauBanc(t)
	b.c.opt.Annonces = annonces.Nouveau()
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.post(c, "/tasks", url.Values{"csrf": {b.csrf(c, "/tasks")}, "action": {"creer"}, "nom": {"Export"}, "periode": {"86400"}, "marge": {"1"}, "gravite": {"warning"}})
	adresse := trouver(t, reURLPing, corps)
	a := b.c.opt.Annonces.Abonner(nil)
	defer b.c.opt.Annonces.Quitter(a)
	b.get(b.client(), "/ping/jeton-inconnu-jeton-inconnu")
	if s := b.c.opt.Annonces.Prendre(a); s != 0 {
		t.Errorf("jeton inconnu annoncé : %s", s)
	}
	b.get(b.client(), adresse[strings.Index(adresse, "/ping/"):])
	if s := b.c.opt.Annonces.Prendre(a); s != annonces.Taches {
		t.Errorf("annoncé : %q", s)
	}
	if !slices.Contains(strings.Fields(annonces.Tout.String()), "tunnels") {
		t.Error("action dans l'interface : tunnels oubliés")
	}
}
