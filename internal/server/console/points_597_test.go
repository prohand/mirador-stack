// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

// Seul administrateur sans code de secours : un point à regarder, et plus une
// coche verte (SPEC § 597).
func TestSeulAdminSansCodesDeSecours(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	const alerte, garder = "aucun code de secours : sans son téléphone", "garder ses codes de secours à l'abri"
	b.executer(t, `DELETE FROM codes_secours`)
	_, page, _ := b.get(c, "/security")
	pageContient(t, page, []string{alerte, `href="/account#secours"`}, []string{garder})
	// Tous déjà utilisés : pareil.
	b.executer(t, `INSERT INTO codes_secours(utilisateur_id, cree_le, empreinte, utilise_le) SELECT id, 1, 'x', 5 FROM utilisateurs`)
	_, page, _ = b.get(c, "/security")
	pageContient(t, page, []string{alerte}, []string{garder})
	// Il en reste un.
	b.executer(t, `INSERT INTO codes_secours(utilisateur_id, cree_le, empreinte, utilise_le) SELECT id, 1, 'y', 0 FROM utilisateurs`)
	_, page, _ = b.get(c, "/security")
	pageContient(t, page, []string{garder}, []string{alerte})
}

// Webhook entrant, machine et personne de Cybersécurité : même fil en haut que
// les autres fiches, et le nom en titre.
func TestFilWebhooksEtCyber(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	b.machinesApprouvees(t, "web1")
	fil := func(liens ...string) string {
		var s strings.Builder
		for i := 0; i < len(liens); i += 2 {
			fmt.Fprintf(&s, `<a href="%s">%s</a><span aria-hidden="true">›</span>`, liens[i], liens[i+1])
		}
		return s.String() + "</nav>"
	}
	_, page, _ := b.get(c, "/integrations/webhooks/new")
	pageContient(t, page, []string{fil("/integrations", "Intégrations"), "</span>Nouveau webhook entrant</h1>"}, []string{`class="fil"`})
	_, page, _ = b.get(c, "/cybersecurity?vue=machines&machine=web1")
	pageContient(t, page, []string{fil("/cybersecurity", "Cybersécurité", "/cybersecurity?vue=machines", "Machines"), "</span>web1</h1>"}, []string{"‹ ", "onglets-cyber"})
	_, page, _ = b.get(c, "/cybersecurity?vue=machines")
	pageContient(t, page, []string{"</span>Cybersécurité</h1>", "onglets-cyber"}, []string{"fil-ariane"})

	csrf := b.csrf(c, pagePers)
	b.post(c, "/cybersecurity", url.Values{"csrf": {csrf}, "action": {"personne-enregistrer"}, "nom": {"Léa"}})
	_, page, _ = b.get(c, pagePers)
	m := regexp.MustCompile(`personne=([^"&]+)"><b>Léa`).FindStringSubmatch(page)
	if m == nil {
		t.Fatal("Léa absente de la liste")
	}
	_, page, _ = b.get(c, pagePers+"&personne="+m[1])
	pageContient(t, page, []string{fil("/cybersecurity", "Cybersécurité", "/cybersecurity?vue=personnes", "Personnes"), "</span>Léa</h1>"}, []string{"‹ ", "onglets-cyber"})
	// Retirée de la liste (lien d'un ancien message) : page claire, avec un retour.
	code, page, _ := b.get(c, pagePers+"&personne=inconnue")
	if code != 404 {
		t.Errorf("code %d", code)
	}
	pageContient(t, page, []string{"Personne introuvable", "Toutes les personnes"}, nil)
}

// Bilan d'une coupure : une colonne sans aucune mesure n'est pas montrée.
func TestCoupuresColonnesVides(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	b.machinesApprouvees(t, "web1", "web2")
	b.executer(t, `UPDATE machines SET site = 'paris'`)
	debut := b.h.maintenant().Add(-3 * time.Hour)
	for _, m := range []string{"web1", "web2"} {
		b.executer(t, `INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le, fin) VALUES ('AgentMuet', ?, 'critical', 'resolue', ?, ?, ?)`,
			`{"alertname":"AgentMuet","instance":"`+m+`"}`, debut.UnixMilli(), debut.UnixMilli(), debut.Add(time.Hour).UnixMilli())
	}
	colonnes := []string{"File d'attente max", "Lots jetés (métriques", "Autonomie du tampon", "Autonomie : ", "Lots jetés : "}
	lire := func() string {
		_, page, _ := b.get(c, "/outages?site=paris")
		pageContient(t, page, []string{"Bilan : site paris", "Relevés reçus : "}, nil)
		return page
	}
	pageContient(t, lire(), nil, colonnes)
	// Une seule machine mesurée : les colonnes sont là.
	b.metriquesSimulees(t, []serieTest{
		{[]string{"__name__", "mirador_agent_queue_bytes", "instance", "web1"}, constante(2 << 20)},
		{[]string{"__name__", "mirador_agent_queue_dropped_total", "instance", "web1"}, constante(0)},
		{[]string{"__name__", "mirador_agent_sent_bytes_total", "instance", "web1"}, func(k int) float64 { return float64(k) * 3000 }},
	})
	pageContient(t, lire(), colonnes, nil)
}

// Téléphone : deux chiffres par ligne dans les rapports, filtres des échéances
// sur une rangée ; disponibilité : plus de « 31 derniers jours » pour 30.
func TestTelephone597(t *testing.T) {
	css, err := os.ReadFile("statique/mirador.css")
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range []string{
		"@media (max-width: 640px) { .rapport-chiffres { grid-template-columns: repeat(2, minmax(0, 1fr));",
		"@media (min-width: 641px) { .echeances-genres { flex-wrap: wrap; } }",
	} {
		if !strings.Contains(string(css), x) {
			t.Errorf("absent de la feuille de style : %s", x)
		}
	}
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	b.machinesApprouvees(t, "web1")
	_, page, _ := b.get(c, "/uptime")
	pageContient(t, page, []string{"<th>Un carré par jour</th>"}, []string{"derniers jours (un"})
}
