// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"

	"mirador-stack/internal/server/annonces"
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
