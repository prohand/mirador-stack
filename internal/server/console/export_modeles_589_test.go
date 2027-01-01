// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/modeles"
)

// Modèles et seuils dans l'export et l'import (SPEC § 589).
func TestExportModeles(t *testing.T) {
	a, b := nouveauBanc(t), nouveauBanc(t)
	ctx, m := t.Context(), a.h.maintenant()
	t.Cleanup(func() { // les modèles personnels sont gardés par le programme, pas par le banc
		a.executer(t, `DELETE FROM modeles_perso`)
		_ = modeles.ChargerPerso(ctx, a.c.db)
	})
	a.machinesApprouvees(t, "web1", "fw", "ancienne")
	b.machinesApprouvees(t, "autre", "fw", "web1") // mêmes noms, autres numéros
	id := func(x *banc, nom string) (n int64) {
		if err := x.c.db.QueryRow(`SELECT id FROM machines WHERE nom = ?`, nom).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	adresse := "https://web1/etat?token=secret-de-test"
	perso := &modeles.Modele{Version: 1, Nom: "maison", Titre: "Maison",
		Parametres: []modeles.Parametre{{Nom: "seuil", Titre: "Seuil", Defaut: 10, Min: 1, Max: 1e6}},
		Listes:     []modeles.ListeParam{{Nom: "pages", Titre: "Pages", Type: "http"}},
		Config:     json.RawMessage(`{"intervalle":"30s"}`),
		Regles:     []modeles.RegleModele{{Nom: "MaisonHaute", Expr: "x > $seuil", Gravite: "warning"}}}
	pas := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	pas(modeles.EnregistrerPerso(ctx, a.c.db, perso, "t", m))
	pas(modeles.DefinirServices(ctx, a.c.db, "linux", []string{"nginx.service", "cron.service"}, "t", m))
	pas(modeles.DefinirAuto(ctx, a.c.db, true, "t", m))
	web1, fw := modeles.PorteeMachine(id(a, "web1")), modeles.PorteeMachine(id(a, "fw"))
	pas(modeles.Definir(ctx, a.c.db, modeles.PorteeParc, "opnsense", modeles.EtatSeuils, map[string]float64{"table_etats": 1e6, "cpu_pct": 87.5}, nil, "t", m))
	pas(modeles.Definir(ctx, a.c.db, modeles.PorteeGroupe("web"), "linux", modeles.EtatActif, map[string]float64{"cpu_pct": 80}, nil, "t", m))
	pas(modeles.Definir(ctx, a.c.db, fw, "opnsense", modeles.EtatActif, nil, nil, "t", m))
	pas(modeles.Definir(ctx, a.c.db, web1, "docker", modeles.EtatIgnore, nil, nil, "t", m))
	pas(modeles.Definir(ctx, a.c.db, web1, "maison", modeles.EtatActif, map[string]float64{"seuil": 20}, map[string][]string{"pages": {adresse, "https://web1/"}}, "t", m))
	pas(modeles.Definir(ctx, a.c.db, modeles.PorteeMachine(id(a, "ancienne")), "linux", modeles.EtatActif, nil, nil, "t", m))

	ca, _ := a.premierAdmin("admin", mdpAdmin)
	cb, _ := b.premierAdmin("admin", mdpAdmin)
	_, yaml, _ := a.get(ca, "/settings/export.yaml")
	if strings.Contains(yaml, "secret-de-test") || !strings.Contains(yaml, "https://web1/etat…") {
		t.Errorf("secret dans l'export : %s", yaml[strings.Index(yaml, "modeles:"):])
	}
	importer := func(x *banc, fichier string) string {
		t.Helper()
		cl := ca
		if x == b {
			cl = cb
		}
		_, page := x.postFichier(cl, "/settings/import", url.Values{"csrf": {x.csrf(cl, "/settings/export")}, "parties": {"modeles"}}, fichier)
		return page
	}

	// Sur le même serveur : rien à changer, l'adresse masquée est reconnue.
	pageContient(t, importer(a, yaml), []string{"seuils de tout le parc : déjà là", "modèles de machine:web1 : déjà là", "modèle personnel « Maison » : déjà là",
		"services attendus du modèle linux : déjà là"}, []string{"ÉCHEC", ": appliqué"})
	if e, _ := modeles.Effectifs(ctx, a.c.db, id(a, "web1"), ""); len(e) != 1 || e[0].Listes["pages"][0] != adresse {
		t.Errorf("adresse perdue : %+v", e)
	}

	// Sur un autre serveur.
	pas(modeles.ChargerPerso(ctx, b.c.db)) // ce serveur ne connaît pas encore « maison »
	page := importer(b, yaml)
	pageContient(t, page, []string{"seuils de tout le parc : appliqué", "modèles de groupe:web : appliqué", "modèles de machine:fw : appliqué", "modèles de machine:web1 : appliqué",
		"modèles de machine:ancienne : ÉCHEC — machine inconnue ici", "modèle personnel « Maison » : appliqué", "services attendus du modèle linux : appliqué",
		"application automatique des modèles : appliqué", "modèles de machine:web1 (maison) : ÉCHEC — adresse avec un secret"}, nil)
	e, err := modeles.Effectifs(ctx, b.c.db, id(b, "fw"), "")
	if err != nil || len(e) != 1 || e[0].Parametres["table_etats"] != 1e6 || e[0].Parametres["cpu_pct"] != 87.5 || e[0].Origines["cpu_pct"] != "parc" {
		t.Errorf("seuils du parc : %+v (%v)", e, err)
	}
	e, err = modeles.Effectifs(ctx, b.c.db, id(b, "web1"), "web")
	if err != nil || len(e) != 2 || e[0].Modele.Nom != "linux" || e[0].Parametres["cpu_pct"] != 80 || len(e[0].Services) != 2 ||
		e[1].Modele.Nom != "maison" || e[1].Parametres["seuil"] != 20 || len(e[1].Listes["pages"]) != 1 {
		t.Errorf("modèles de web1 : %+v (%v)", e, err)
	}
	if i, _ := modeles.Ignores(ctx, b.c.db, id(b, "web1")); !i["docker"] {
		t.Error("modèle retiré de web1 : oublié")
	}
	if !modeles.LireAuto(ctx, b.c.db) || !b.c.groupeConnu(ctx, "web") {
		t.Error("application automatique ou groupe « web » absent")
	}
	if rs, _ := alertes.ListerRegles(ctx, b.c.db); !strings.Contains(nomsRegles(rs), "MaisonHaute") {
		t.Error("règle du modèle personnel absente")
	}
	pageContient(t, importer(b, yaml), []string{"modèles de groupe:web : déjà là", "modèles de machine:fw : déjà là"}, []string{"appliqué"})

	// Fichier d'avant, et fichier retouché à la main.
	avant, _, _ := strings.Cut(yaml, "modeles:")
	_, apres, _ := strings.Cut(yaml, "\nmodules:")
	pageContient(t, importer(b, avant+"modules:"+apres), []string{"absents de ce fichier"}, nil)
	pageContient(t, importer(b, strings.Replace(yaml, "etat: ignore", `etat: ""`, 1)), []string{"(docker) : ÉCHEC — état invalide"}, nil)
	pageContient(t, importer(b, strings.Replace(yaml, "cpu_pct: 87.5", "cpu_pct: 870", 1)), []string{"(opnsense) : ÉCHEC"}, []string{"seuils de tout le parc : appliqué"})
}

func nomsRegles(rs []alertes.Regle) string {
	var l []string
	for _, r := range rs {
		l = append(l, r.Nom)
	}
	return strings.Join(l, " ")
}
