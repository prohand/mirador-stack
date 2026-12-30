// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"encoding/json"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/i18n"
)

// Tests de la SPEC § 566 : silences et journal d'audit en phrases, pages
// Disponibilité, Santé et Reprise plus courtes.

func TestCibleEnClair(t *testing.T) {
	for _, x := range []struct{ texte, fr, en string }{
		{"machine:pve1", "Machine pve1", "Machine pve1"},
		{"site:maison", "Site maison", "Site maison"},
		{`{alertname="AgentMuet"}`, "« Agent muet »", "« Agent silent »"},
		{`{alertname="AgentMuet", instance="nas"}`, "« Agent muet » · Machine nas", ""},
	} {
		if v := lireCibleClaire(x.texte).EnTexte(i18n.FR); v != x.fr {
			t.Errorf("%s : %q, attendu %q", x.texte, v, x.fr)
		}
	}
	// Illisible en mots : le texte enregistré, tel quel.
	if v := lireCibleClaire(`{a=~"x.*y", b!="z"}`).EnTexte(i18n.FR); !strings.Contains(v, "x.*y") {
		t.Errorf("sélecteur libre perdu : %q", v)
	}
	p, ok := inhibitionClaire(i18n.FR, `{alertname="AgentMuet"}`, `{severity=~"warning|info"}`, []string{"instance"})
	if !ok || p != "Quand « Agent muet » est en cours, Mirador fait taire les avertissements et les infos de la même machine." {
		t.Errorf("règle de silence : %q %v", p, ok)
	}
	if _, ok := inhibitionClaire(i18n.FR, `{x=~"a.*"}`, `{y!="b"}`, nil); ok {
		t.Error("sélecteurs libres mis en phrase : le sens serait faux")
	}
}

// Ce qui était enregistré en une ligne est découpé en champs.
func TestAuditTextesEnClair(t *testing.T) {
	heure := func(h int) string {
		return time.Date(2026, 12, 30, h, 0, 0, 0, time.UTC).In(Fuseau()).Format("02/01/2006 15:04")
	}
	for _, x := range []struct {
		nom       string
		l         ligneAudit
		cle, v, a string // champ cherché, valeur nouvelle, valeur d'avant
	}{
		{"maintenance qui revient", ligneAudit{Action: "maintenance", Apres: `machine:pve1 {"jours":["dim"],"heure":"03:00","duree":"2h0m0s"} Mises à jour`}, "Commentaire", "Mises à jour", ""},
		{"maintenance qui revient, cible", ligneAudit{Action: "maintenance", Apres: `machine:pve1 {"jours":["dim"],"heure":"03:00","duree":"2h0m0s"} Mises à jour`}, "Cible", "Machine pve1", ""},
		{"maintenance d'une fois", ligneAudit{Action: "maintenance_modifiee", Avant: "site:maison du 2026-12-30T18:00:00Z au 2026-12-30T20:00:00Z a", Apres: "site:maison du 2026-12-30T18:00:00Z au 2026-12-30T21:00:00Z a"},
			"Quand", heure(18) + " → " + heure(21), heure(18) + " → " + heure(20)},
		{"ancienne maintenance", ligneAudit{Action: "maintenance", Apres: "machine:nas  ménage"}, "Cible", "Machine nas", ""},
		{"silence", ligneAudit{Action: "silence", Apres: `{alertname="CpuEleve"} du 2026-12-30T18:00:00Z au 2026-12-30T20:00:00Z : essai`}, "Cible", "« CPU élevé »", ""},
		{"dépendance", ligneAudit{Action: "dependance", Apres: "machine:nas dépend de switch1 coupure"}, "Dépend de", "switch1", ""},
		{"échéances", ligneAudit{Action: "machine_echeances", Avant: "garantie aucune, support aucune", Apres: "garantie 2028-06-30, support aucune"}, "Fin de garantie", "30/06/2028", "aucune"},
		{"rôle", ligneAudit{Action: "utilisateur_role", Avant: "role=lecture", Apres: "role=admin"}, "Rôle", "Administrateur", "Lecture"},
		{"étape", ligneAudit{Action: "machine_reprise", Avant: "0", Apres: "2"}, "", "Stockage", "Étape trouvée par Mirador"},
		{"objectif", ligneAudit{Action: "objectif_disponibilite", Avant: "99.5", Apres: "99.9"}, "Objectif", "99,9\u00a0%", "99,5\u00a0%"},
		{"seuil d'un modèle", ligneAudit{Action: "modele_actif", Avant: `{"temp_max":70}`, Apres: `{"temp_max":65}`}, "Température d'un capteur (alerte au-dessus de)", "65 °C", "70 °C"},
	} {
		vu := false
		ch := changementsAudit(i18n.FR, x.l)
		for _, c := range ch {
			vu = vu || (c.Cle == x.cle && c.Apres == x.v && c.Avant == x.a)
		}
		if !vu {
			t.Errorf("%s : %q = %q → %q absent de %+v", x.nom, x.cle, x.a, x.v, ch)
		}
	}
	// Valeur masquée (compte « lecture ») : rien n'est relu ni découpé.
	for _, c := range changementsAudit(i18n.FR, ligneAudit{Action: "dependance", Apres: masqueAudit}) {
		if c.Apres != masqueAudit {
			t.Errorf("masque perdu : %+v", c)
		}
	}
	// Forme inconnue : le texte enregistré reste lisible, rien n'est perdu.
	if ch := changementsAudit(i18n.FR, ligneAudit{Action: "maintenance", Apres: "n'importe quoi"}); len(ch) != 1 || ch[0].Apres != "n'importe quoi" {
		t.Errorf("forme inconnue : %+v", ch)
	}
}

// Une liste dit quels éléments ont changé, pas combien.
func TestAuditListesEnClair(t *testing.T) {
	ch := changementsAudit(i18n.FR, ligneAudit{Action: "sondes",
		Avant: `[{"nom":"Box","cible":"192.0.2.1"},{"nom":"NAS","cible":"192.0.2.2"}]`,
		Apres: `[{"nom":"NAS","cible":"192.0.2.3"},{"nom":"Site","cible":"https://exemple.fr"}]`})
	attendu := []changement{{"Ajouté", "", "Site"}, {"Supprimé", "Box", ""}, {"NAS › Cible", "192.0.2.2", "192.0.2.3"}}
	if len(ch) != 3 || ch[0] != attendu[0] || ch[1] != attendu[1] || ch[2] != attendu[2] {
		t.Errorf("liste : %+v", ch)
	}
	// Beaucoup d'éléments : six noms, puis le nombre.
	var l []map[string]string
	for i := range 40 {
		l = append(l, map[string]string{"nom": "S" + string(rune('A'+i%26)) + string(rune('a'+i/26))})
	}
	b, _ := json.Marshal(l)
	ch = changementsAudit(i18n.FR, ligneAudit{Action: "sondes", Avant: "[]", Apres: string(b)})
	if len(ch) != 1 || !strings.HasSuffix(ch[0].Apres, "et 34 de plus") {
		t.Errorf("longue liste : %+v", ch)
	}
	// Deux éléments du même nom : on ne devine pas lequel a changé.
	if _, ok := listesChangees(i18n.FR, `[{"nom":"A"},{"nom":"A"}]`, "[]"); ok {
		t.Error("noms en double acceptés")
	}
}

// Chaque action écrite au journal a sa phrase : un code tout seul
// (« ipam_reseau_vlan ») ne dit rien à l'écran.
func TestActionsAuditOntUnePhrase(t *testing.T) {
	ligne := regexp.MustCompile(`Audit(er|Tx|e)?\(|[ .]audit\(|INSERT INTO audit`)
	code := regexp.MustCompile(`["']([a-z0-9]+(?:_[a-z0-9]+)+)["']`)
	variable := regexp.MustCompile(`\baction(?:, \w+)* :?= "([a-z0-9]+(?:_[a-z0-9]+)+)"`)
	vus := 0
	err := filepath.WalkDir("..", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for _, l := range strings.Split(string(b), "\n") {
			var m []string
			if ligne.MatchString(l) {
				m = code.FindStringSubmatch(l)
			}
			if m == nil {
				m = variable.FindStringSubmatch(l)
			}
			if m == nil {
				continue
			}
			vus++
			if phrasesAudit[m[1]] == "" {
				t.Errorf("%s : l'action « %s » n'a pas de phrase dans phrasesAudit", p, m[1])
			}
		}
		return nil
	})
	if err != nil || vus < 100 {
		t.Fatalf("lecture du code : %v, %d actions vues", err, vus)
	}
	// Codes assemblés dans le code (« renommer_ » + sorte).
	for _, a := range []string{"renommer_site", "renommer_type", "renommer_groupe", "fusionner_site", "fusionner_type", "fusionner_groupe",
		"modele_actif", "modele_ignore", "modele_retire", "cyber_personne_depart", "cyber_personne_retour", "cyber_personne_retirer",
		"alerte_logs_ajouter", "alerte_logs_modifier", "alerte_logs_basculer", "alerte_logs_supprimer",
		"olvid_accepter", "olvid_refuser", "olvid_supprimer", "olvid_sas", "olvid_inviter"} {
		if phrasesAudit[a] == "" {
			t.Errorf("action %s sans phrase", a)
		}
	}
	for a, p := range phrasesAudit {
		if i18n.T(i18n.EN, p) == p && p != "Types" {
			t.Errorf("%s : « %s » sans traduction", a, p)
		}
	}
}

// Page des silences : phrases et noms affichés, sélecteur dans l'info-bulle.
func TestPageSourdineEnClair(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	b.post(cl, "/mute", url.Values{"csrf": {b.csrf(cl, "/mute")}, "action": {"maintenance"}, "cible": {"site:maison"}, "duree": {"2h"}, "commentaire": {"travaux"}})
	b.post(cl, "/mute", url.Values{"csrf": {b.csrf(cl, "/mute")}, "action": {"inhibition"}, "mode_cible": {"simple"}, "i_source": {"AgentMuet"},
		"i_grav": {"warning", "info"}, "i_egales": {"instance"}})
	_, corps, _ := b.get(cl, "/mute")
	for _, x := range []string{"Site <b>maison</b>", "Quand « Agent muet » est en cours"} {
		if !strings.Contains(corps, x) {
			t.Errorf("%q absent", x)
		}
	}
	if strings.Contains(corps, "<code>site:maison</code>") {
		t.Error("cible montrée avec son nom technique")
	}
}

// Mots « (s) » : accordés, sauf dans les textes qui passent par tf ou accord.
func TestPlusDePlurielsEntreParentheses(t *testing.T) {
	brut := regexp.MustCompile(`\{\{-?\s*t "[^"]*\((s|x|e|es)\)`)
	err := fs.WalkDir(fichiers, "gabarits", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(fichiers, p)
		for _, m := range brut.FindAllString(string(b), -1) {
			t.Errorf("%s : %s… s'écrit avec accord ou tf", p, m)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}
