// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/modeles"
	"mirador-stack/internal/server/notif"
)

// Tests de la SPEC § 567 : pages Alerte, Événements, Bases de données,
// Conteneur, Domaine et Mises à jour des agents plus claires.

// Valeurs d'une alerte : une seule si elle n'a pas bougé, sinon son moment.
func TestValeursAlerte(t *testing.T) {
	for _, x := range []struct {
		debut, haut, fin float64
		oui, enCours     bool
		voulu            string
	}{
		{90, 90, 90, false, true, " 90"},
		{0, 91, 0, false, true, "au début 0|plus haut 91|maintenant 0"},
		{80, 95, 95, false, false, "au début 80|à la fin 95"},
		{0, 1, 0, true, true, ""},
	} {
		d := donneesAlerte{OuiNon: x.oui, EnCours: x.enCours}
		d.A.ValeurDebut, d.A.ValeurMax, d.A.Valeur = x.debut, x.haut, x.fin
		var l []string
		for _, v := range d.Valeurs() {
			l = append(l, v.Quand+" "+v.Valeur)
		}
		if got := strings.Join(l, "|"); got != x.voulu {
			t.Errorf("%+v : %q", x, got)
		}
	}
}

// Page d'une alerte : chaque action une seule fois, avec son commentaire.
func TestPageAlerteSansDoublon(t *testing.T) {
	b := nouveauBanc(t)
	m := b.h.maintenant().UnixMilli()
	b.machinesApprouvees(t, "nas")
	b.executer(t, `INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le, resume) VALUES ('AgentMuet',
		'{"alertname":"AgentMuet","instance":"nas"}', 'critical', 'active', ?, ?, 'muet')`, m, m)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, x, _ := b.get(c, "/alerts/1")
	for _, action := range []string{"acquitter", "silence"} {
		if n := strings.Count(x, `name="action" value="`+action+`"`); n != 1 {
			t.Errorf("%s : %d formulaires", action, n)
		}
	}
	if n := strings.Count(x, `name="commentaire"`); n < 2 {
		t.Errorf("commentaire : %d", n)
	}
	// 7 jours : plus que silenceSansCode, le code est demandé.
	pageContient(t, x, []string{`value="168h" data-code>`, "Sélecteur :"}, []string{"Passée en alerte", "<th>Fin</th>", "<th>Prise en charge</th>", "Accusé de réception", "Silence en un clic"})
	b.executer(t, `UPDATE alertes SET acquittee_par = 'admin', acquittee_le = ?`, m)
	_, x, _ = b.get(c, "/alerts/1")
	pageContient(t, x, []string{"<th>Prise en charge</th>", "Prise en charge ▾", "Reprendre"}, []string{"Acquitter ▾"})
}

// Réglages qui se suivent : réunis à partir de trois, jamais mêlés au reste.
func TestReunirReglages(t *testing.T) {
	m := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	ev := func(min int, typ, qui string) evenement {
		return evenement{Le: m.Add(-time.Duration(min) * time.Minute), Type: typ, Qui: qui}
	}
	r, a := evReglage, evAlerte
	l := reunirReglages([]evenement{ev(1, r, "a"), ev(2, r, "b"), ev(3, r, "a"), ev(4, a, ""), ev(5, r, "a"), ev(6, r, "a")})
	if len(l) != 4 || len(l[0].Groupe) != 3 || l[0].Auteurs() != "a, b" || !l[0].Premier().Le.Equal(m.Add(-3*time.Minute)) || l[1].Groupe != nil || l[2].Groupe != nil {
		t.Errorf("%+v", l)
	}
	if reunirReglages(nil) != nil {
		t.Error("vide attendu")
	}
}

// Page Événements : réunis dans la liste, à plat quand on les demande ; la
// colonne de droite ne montre plus « machine:2 ».
func TestPageEvenementsReglages(t *testing.T) {
	b := nouveauBanc(t)
	m := b.h.maintenant()
	b.machinesApprouvees(t, "nas")
	for i := range 3 {
		b.executer(t, `INSERT INTO audit(le, qui, action, objet) VALUES (?, 'web:lea', 'modele_applique', 'machine:2 physique')`, m.Add(-time.Duration(i+1)*time.Second).Unix())
	}
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, x, _ := b.get(c, "/events")
	pageContient(t, x, []string{`<details class="ev-groupe"`, "réglages de suite", "lea"}, []string{"machine:2 physique</"})
	_, x, _ = b.get(c, "/events?type=reglage")
	pageContient(t, x, []string{`class="ev-ligne"`}, []string{`class="ev-groupe"`, "machine:2 physique</"})
	if e := (evenement{Type: evReglage, Objet: "2"}); e.Ou() != "" {
		t.Errorf("objet technique : %q", e.Ou())
	}
	for cible, voulu := range map[string]string{"machine:nas": "nas", "site:maison": "site maison", `{a="b"}`: `{a="b"}`} {
		if v := cibleEnMots(cible); v != voulu {
			t.Errorf("%s : %q", cible, v)
		}
	}
	if e := (evenement{Type: evSonde, Objet: "site web"}); e.Ou() != "site web" {
		t.Errorf("sonde : %q", e.Ou())
	}
}

// Bases : repliées seulement s'il y en a plus de deux qui vont bien ; aucune perdue.
func TestBasesRepliees(t *testing.T) {
	ok, ko := baseSuivie{Etat: "ok"}, baseSuivie{Etat: "attention"}
	for _, x := range []struct {
		bases             []baseSuivie
		grandes, repliees int
	}{
		{nil, 0, 0}, {[]baseSuivie{ok, ok, ko}, 3, 0}, {[]baseSuivie{ko, ok, ok, ok}, 1, 3}, {[]baseSuivie{ok, ok, ok}, 0, 3},
	} {
		v := vueBases{Bases: x.bases}
		if g, r := len(v.Grandes()), len(v.Repliees()); g != x.grandes || r != x.repliees {
			t.Errorf("%d bases : %d grandes, %d repliées", len(x.bases), g, r)
		}
	}
	b := bancBases(t, pareilBase, map[string]string{"pg1": "postgres", "pg2": "postgres", "my1": "mariadb"})
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(c, cheminBases)
	pageContient(t, corps, []string{"3 bases qui vont bien", `<details class="base-calme"`, "/dashboards/bases-de-donnees?instance=pg1"}, nil)
	if n := strings.Count(corps, `<details class="base-calme"`); n != 3 {
		t.Errorf("%d lignes", n)
	}
}

// Conteneur : les changements de sa machine sont à part.
func TestFicheConteneurEvenementsMachine(t *testing.T) {
	b := nouveauBanc(t)
	m := b.h.maintenant()
	b.metriquesSimulees(t, []serieTest{
		{[]string{"__name__", "node_docker_container_running", "instance", "web1", "name", "appli", "state", "running"}, constante(1)}})
	b.machinesApprouvees(t, "web1")
	b.executer(t, `INSERT INTO changements(machine, le, type, detail) VALUES ('web1', ?, 'paquets', 'openssl 1 → 2')`, m.Add(-time.Hour).Unix())
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, x, _ := b.get(c, "/containers/web1/appli")
	pageContient(t, x, []string{"Sur sa machine, web1", "1 paquet mis à jour"}, []string{"Alertes en cours</h2>"})
	if i, j := strings.Index(x, "Rien depuis 7 jours."), strings.Index(x, "Sur sa machine, web1"); i < 0 || i > j {
		t.Errorf("ordre : %d %d", i, j)
	}
}

// Domaine : la colonne « Domaine » ne reste que si elle apprend quelque chose.
func TestDomaineUnSeulNom(t *testing.T) {
	d := donneesDomaine{}
	d.Nom = "a.fr"
	d.Changes = []changementDNS{{Domaine: "a.fr"}}
	if !d.UnSeulNom() {
		t.Error("un seul nom")
	}
	d.Certs = []certificatPage{{Domaine: "www.a.fr"}}
	if d.UnSeulNom() {
		t.Error("sous-domaine suivi à part : à nommer")
	}
}

// Agents : ce qui est en échec ou en retard d'abord, le reste replié.
func TestMajARegarder(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "nas", "web1", "web2")
	b.executer(t, `UPDATE machines SET version_agent = '0.6.2', maj_echec = CASE nom WHEN 'nas' THEN '0.6.3 : pas de battement' ELSE '' END`)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, x, _ := b.get(c, "/updates")
	pageContient(t, x, []string{`id="machines-a-jour"`, "machines à jour", `<details class="carte" id="vagues">`}, nil)
	i, j := strings.Index(x, "pas de battement"), strings.Index(x, `id="machines-a-jour"`)
	if i < 0 || i > j {
		t.Errorf("échec après les machines à jour : %d %d", i, j)
	}
	if strings.Index(x, `id="machines"`) > strings.Index(x, `id="github"`) {
		t.Error("machines sous le déploiement")
	}
	_, x, _ = b.get(c, "/updates?etat="+majAJour)
	pageContient(t, x, nil, []string{`id="machines-a-jour"`, "pas de battement"})
}

// Toute règle fournie, ou nommée dans les réglages, a un nom en anglais.
func TestNomsDeReglesEnAnglais(t *testing.T) {
	noms := notif.ReglagesDefaut().ReglesPanne
	for _, r := range append(alertes.ReglesMirador(), modeles.Regles()...) {
		noms = append(noms, r.Nom)
	}
	for _, n := range noms {
		if l := libelleRegle(n); i18n.T(i18n.EN, l) == l {
			t.Errorf("%s : « %s » pas traduit", n, l)
		}
	}
	if g := entreGuillemets(i18n.EN, "x"); g != "“x”" {
		t.Errorf("guillemets : %s", g)
	}
}
