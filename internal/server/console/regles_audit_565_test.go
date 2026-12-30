// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/tsdb"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/modeles"
)

// SPEC § 565 : un seul formulaire de règle à la fois, journal d'audit en
// clair, noms de règles sans doublon, règle remplacée par un modèle signalée,
// modèles qui servent en premier.

func TestTypeDeNouvelleRegle(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(c, "/rules/new")
	for _, m := range modelesRegles {
		if !strings.Contains(corps, `href="/rules/new?type=`+m.Cle+`"`) {
			t.Errorf("type %s absent", m.Cle)
		}
	}
	if strings.Contains(corps, `name="modele"`) || strings.Contains(corps, `action="/rules/save"`) {
		t.Error("un formulaire est ouvert avant le choix du type")
	}
	_, corps, _ = b.get(c, "/rules/new?type=disque")
	if strings.Count(corps, `name="modele"`) != 1 || !strings.Contains(corps, `name="modele" value="disque"`) || strings.Contains(corps, `action="/rules/save"`) {
		t.Error("disque : il faut son formulaire, et lui seul")
	}
	_, corps, _ = b.get(c, "/rules/new?type=perso")
	if strings.Contains(corps, `name="modele"`) || !strings.Contains(corps, `action="/rules/save"`) {
		t.Error("personnalisée : il faut le formulaire complet, et lui seul")
	}
	// Type inconnu : retour au choix. Règle préparée ailleurs : complet.
	if _, corps, _ = b.get(c, "/rules/new?type=%3Cscript%3E"); strings.Contains(corps, `action="/rules/save"`) || strings.Contains(corps, "<script>\"") {
		t.Error("type inconnu accepté")
	}
	if _, corps, _ = b.get(c, "/rules/new?depuis=requetes&codes=5xx"); !strings.Contains(corps, `action="/rules/save"`) {
		t.Error("règle préparée depuis Trafic web : formulaire complet absent")
	}
	// Erreur de saisie : on revient sur le même type.
	_, _, ent := b.post(c, "/rules/new", url.Values{"csrf": {b.csrf(c, "/rules/new?type=cpu")}, "modele": {"cpu"}, "nom": {"X"}, "seuil": {"beaucoup"}, "pour": {"5m"}, "gravite": {"warning"}})
	if l := ent.Get("Location"); l != "/rules/new?type=cpu" {
		t.Errorf("après une erreur : %q", l)
	}
}

func TestAuditEnClair(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	r := alertes.Regle{Nom: "PoolZfsDegrade", Groupe: "perso", Expr: `vue{a="b"} < 3`, Gravite: alertes.Avertissement, Active: true, Origine: "interface", Intervalle: alertes.Duree(time.Minute)}
	enregistrer := func() {
		t.Helper()
		if _, err := alertes.Enregistrer(t.Context(), b.c.db, []alertes.Regle{r}, "admin", b.h.maintenant()); err != nil {
			t.Fatal(err)
		}
	}
	enregistrer()
	r.Gravite = alertes.Critique
	enregistrer()
	r.Active = false
	enregistrer()
	_, corps, _ := b.get(c, "/audit")
	for _, attendu := range []string{
		"Règle « Pool ZFS dégradé » créée</a>", `title="PoolZfsDegrade"`, "Expression : <ins>vue{a=&#34;b&#34;} &lt; 3</ins>", "Active : <ins>oui</ins>",
		"Règle « Pool ZFS dégradé » modifiée</a>", "Gravité : <del>Avertissement</del> → <ins>Critique</ins>",
		"Règle « Pool ZFS dégradé » désactivée</a>", "Active : <del>oui</del> → <ins>non</ins>",
	} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("%q absent", attendu)
		}
	}
	for _, trop := range []string{`\u003c`, "gravite : ", "Origine : ", "Nom : <ins>"} {
		if strings.Contains(corps, trop) {
			t.Errorf("%q encore là", trop)
		}
	}
	// La recherche trouve le nom affiché comme le nom technique.
	for _, q := range []string{"pool zfs", "PoolZfs"} {
		if _, corps, _ = b.get(c, "/audit?q="+url.QueryEscape(q)); !strings.Contains(corps, "Pool ZFS dégradé") {
			t.Errorf("recherche %q : rien", q)
		}
	}
	if _, corps, _ = b.get(c, "/audit?q=rien+de+tel"); strings.Contains(corps, "Pool ZFS dégradé") {
		t.Error("recherche sans rapport : règle trouvée")
	}
	// L'export garde les valeurs enregistrées, lisibles.
	if _, corps, _ = b.get(c, "/audit.csv"); strings.Contains(corps, `\u003c`) || !strings.Contains(corps, `""gravite"":""critical""`) {
		t.Error("export CSV")
	}
}

func TestJSONLisible(t *testing.T) {
	for s, attendu := range map[string]string{
		`{"e":"a \u003c b \u0026 c"}`: `{"e":"a < b & c"}`,
		`{"e":"\\u003c"}`:             `{"e":"\\u003c"}`, // barre oblique écrite par quelqu'un : pas un code
		`{"e":"\u00e9 \u003E"}`:       `{"e":"\u00e9 >"}`,
		`texte \u003c`:                `texte \u003c`,
		`{"e":"fin \u003`:             `{"e":"fin \u003`,
		"":                            "",
	} {
		if r := jsonLisible(s); r != attendu {
			t.Errorf("%s → %s", s, r)
		}
	}
	if ch := clesChangees("", `{"a":"x\"y","b":true,"c":1.5}`); len(ch) != 3 || ch[0].Apres != `x"y` || ch[1].Apres != "oui" || ch[2].Apres != "1.5" {
		t.Errorf("valeurs : %+v", ch)
	}
	if v := valeurChampL(i18n.EN, "gravite", "warning"); v != "Warning" {
		t.Errorf("anglais : %q", v)
	}
	if v := champAuditL(i18n.FR, "etiquettes.equipe"); v != "Étiquettes ajoutées › equipe" {
		t.Errorf("champ : %q", v)
	}
}

// Deux règles n'ont le même nom affiché que si l'une remplace l'autre (la
// page le dit alors).
func TestNomsDeReglesUniques(t *testing.T) {
	remplacees := modeles.Remplacees()
	for _, l := range []i18n.Langue{i18n.FR, i18n.EN} {
		vus := map[string]string{}
		for _, r := range append(alertes.ReglesMirador(), modeles.Regles()...) {
			nom := i18n.T(l, libelleRegle(r.Nom))
			if autre, ok := vus[nom]; ok && len(remplacees[autre]) == 0 && len(remplacees[r.Nom]) == 0 {
				t.Errorf("%s et %s : même nom « %s »", autre, r.Nom, nom)
			}
			vus[nom] = r.Nom
		}
	}
}

func TestRegleRemplaceeParUnModele(t *testing.T) {
	b := nouveauBanc(t)
	db, err := tsdb.Open(t.TempDir(), nil, nil, tsdb.DefaultOptions(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	m := b.h.maintenant()
	app := db.Appender(context.Background())
	for _, i := range []string{"pve1", "pve2"} {
		_, _ = app.Append(0, labels.FromStrings("__name__", "mirador_machine_regle_remplacee", "instance", i, "regle", "PoolZfsDegrade"), m.Add(-time.Minute).UnixMilli(), 1)
		_, _ = app.Append(0, labels.FromStrings("__name__", "mirador_machine_modele", "instance", i, "modele", "zfs"), m.Add(-time.Minute).UnixMilli(), 1)
	}
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}
	b.c.lecteur = alertes.NouveauLecteur(db, nil)
	var rs []alertes.Regle
	for _, r := range append(alertes.ReglesMirador(), modeles.Regles()...) {
		if r.Nom == "PoolZfsDegrade" || r.Nom == "ZfsPoolDegrade" || r.Nom == "RaidLogicielDegrade" {
			rs = append(rs, r)
		}
	}
	if _, err := alertes.Enregistrer(t.Context(), b.c.db, rs, "test", m); err != nil || len(rs) != 3 {
		t.Fatal(len(rs), err)
	}
	c, _ := b.premierAdmin("admin", mdpAdmin)
	attendu := `Remplacée par le modèle <a href="/templates#zfs">ZFS</a> (2 machines)`
	if _, corps, _ := b.get(c, "/rules"); strings.Count(corps, "Remplacée par le modèle") != 1 || !strings.Contains(corps, attendu) {
		t.Error("liste : la règle remplacée n'est pas signalée, ou une autre l'est")
	}
	if _, corps, _ := b.get(c, "/rules/edit/PoolZfsDegrade"); !strings.Contains(corps, attendu) {
		t.Error("page de la règle : remplacement absent")
	}
	if _, corps, _ := b.get(c, "/rules/edit/RaidLogicielDegrade"); strings.Contains(corps, "Remplacée par le modèle") {
		t.Error("règle non remplacée signalée à tort")
	}
}

func TestModelesUtilisesDAbord(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "web1")
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(c, "/templates")
	if strings.Contains(corps, "Utilisés ou détectés chez vous") || strings.Contains(corps, "Autres modèles") {
		t.Error("aucun modèle porté : pas de parties")
	}
	var id int64
	if err := b.db.QueryRow(`SELECT id FROM machines WHERE nom = 'web1'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if err := modeles.Definir(t.Context(), b.db, modeles.PorteeMachine(id), "zfs", modeles.EtatActif, nil, nil, "test", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	code, corps, _ := b.get(c, "/templates")
	ordre := []string{"Utilisés ou détectés chez vous", `modele" id="zfs"`, "Autres modèles", `modele" id="docker"`}
	pos := -1
	for _, x := range ordre {
		p := strings.Index(corps, x)
		if code != http.StatusOK || p <= pos {
			t.Fatalf("%q mal placé (%d)", x, p)
		}
		pos = p
	}
	for _, trop := range []string{"· 0 seuil", "· 0 service", "<strong>ZfsPoolDegrade"} {
		if strings.Contains(corps, trop) {
			t.Errorf("%q encore affiché", trop)
		}
	}
}
