// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/cyber"
)

// L'alerte « Attaques web » montre les requêtes de l'adresse (SPEC § 382).
func TestRequetesAlerte(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "web1", "web2")
	c, _ := b.premierAdmin("admin", mdpAdmin)
	m := b.h.maintenant()
	e := &cyber.Evenements{DB: b.c.db, Journal: b.c.journal}
	noter := func(machine, ip, detail string, n int, il time.Duration) {
		e.Noter(cyber.Evenement{Type: cyber.WebAttaque, Machine: machine, Adresse: ip, Detail: detail, N: n, Dernier: m.Add(-il)})
	}
	alerte := func(ip string) string {
		r, err := b.c.db.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le) VALUES ('AttaquesWeb', ?, 'info', 'active', ?, ?)`,
			fmt.Sprintf(`{"alertname":"AttaquesWeb","instance":"web1","adresse":%q}`, ip), m.Add(-30*time.Minute).UnixMilli(), m.Add(-30*time.Minute).UnixMilli())
		if err != nil {
			t.Fatal(err)
		}
		id, _ := r.LastInsertId()
		_, x, _ := b.get(c, fmt.Sprintf("/alerts/%d", id))
		return x
	}
	noter("web1", "198.51.100.9", "fichier · site.example/.env · 404", 30, 50*time.Minute) // avant l'alerte : c'est ce qui l'a déclenchée
	noter("web1", "198.51.100.9", "fichier · site.example/.env · 404", 12, 5*time.Minute)
	noter("web1", "198.51.100.9", "sql · site.example/<b> · 403", 7, 5*time.Minute)
	noter("web1", "198.51.100.9", "connexion · site.example/wp-login.php · 200", 9, 5*time.Minute)
	noter("web1", "198.51.100.9", "fichier · site.example · 0", 1500, 5*time.Minute)
	noter("web1", "198.51.100.9", "sql · vieux.example/ · 403", 5, 5*time.Hour)
	noter("web2", "198.51.100.9", "sql · autre-machine.example/ · 403", 5, 5*time.Minute)
	noter("web1", "198.51.100.8", "sql · autre-adresse.example/ · 403", 5, 5*time.Minute)
	e.Ecrire(t.Context(), m)
	pageContient(t, alerte("198.51.100.9"), []string{"Requêtes de " + string(avecFiches("198.51.100.9")), "site.example/.env", `<td class="nombre">42</td>`, "site.example/&lt;b&gt;", "injection SQL",
		"mot de passe refusé", "réponse inconnue pour 1", "sans la page", "/address?ip=198.51.100.9"}, []string{"vieux.example", "autre-machine", "autre-adresse", "à regarder</span>", "site.example/<b>"})
	noter("web1", "198.51.100.9", "fichier · site.example/sauvegarde.sql · 200", 1, 5*time.Minute)
	e.Ecrire(t.Context(), m)
	pageContient(t, alerte("198.51.100.9"), []string{"à regarder</span>", "la page a répondu"}, []string{"rien n'a répondu"})
	noter("web1", "198.51.100.20", "sql · site.example/a · 403", 60, 5*time.Minute)
	e.Ecrire(t.Context(), m)
	pageContient(t, alerte("198.51.100.20"), []string{"rien n'a répondu"}, []string{"à regarder</span>"})
	pageContient(t, alerte("203.0.113.50"), []string{"Aucune page gardée"}, nil)
	// Trop de pages d'un coup : le nombre et la vraie raison, pas « supprimées
	// après 7 jours » ; chaque lien une seule fois (SPEC § 620).
	noter("web1", "198.51.100.30", "fichier · site.example · 0", 103, 5*time.Minute)
	e.Ecrire(t.Context(), m)
	x := alerte("198.51.100.30")
	pageContient(t, x, []string{"Requêtes comptées : 103.", "Chronologie"}, []string{"Aucune page gardée", "Ce qui suit « ? »"})
	if n := strings.Count(x, "Bloquer l'adresse"); n != 1 {
		t.Errorf("lien pour bloquer l'adresse : %d fois, 1 attendue", n)
	}
	pageContient(t, alerte("-"), []string{`id="requetes"`, "Aucune page gardée"}, []string{"/address?ip=-"})
}

// Collecteur ou domaine nommé par une alerte : son nom mène à sa fiche, dans
// les deux listes d'étiquettes (trouvé par l'essai des navigateurs, 02/01).
func TestAlerteLienCollecteur(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "switch1", "col-lan")
	c, _ := b.premierAdmin("admin", mdpAdmin)
	m := b.h.maintenant().UnixMilli()
	r, err := b.c.db.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le) VALUES ('X', '{"alertname":"X","instance":"switch1","collecteur":"col-lan"}', 'info', 'active', ?, ?)`, m, m)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := r.LastInsertId()
	_, x, _ := b.get(c, fmt.Sprintf("/alerts/%d", id))
	if n := strings.Count(x[strings.Index(x, "Étiquettes</h2>"):], `href="/machines/col-lan"`); n < 2 {
		t.Errorf("%d lien(s) vers le collecteur, 2 attendus", n)
	}
	if x := string(valeurEtiquette(etiquette{Nom: "domaine", Valeur: "example.org"})); !strings.Contains(x, `href="/domains/example.org"`) {
		t.Errorf("domaine sans lien : %s", x)
	}
}
