// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/i18n"
)

// Tests de la SPEC § 568 : IPAM, vue d'ensemble, configuration des agents,
// incident long, conteneurs, cybersécurité, échéances, consommation.

func TestFinCourte(t *testing.T) {
	for _, x := range [][3]string{
		{"192.168.1.100", "192.168.1.199", ".199"},
		{"10.0.0.10", "10.0.1.20", "10.0.1.20"},
		{"192.168.1.1", "192.168.10.9", "192.168.10.9"},
		{"fd00::1", "fd00::9", "fd00::9"},
	} {
		if got := finCourte(x[0], x[1]); got != x[2] {
			t.Errorf("%v : %s", x, got)
		}
	}
}

// Chaque champ est dans un sujet et un seul ; aucun n'est perdu.
func TestGroupesAgentComplets(t *testing.T) {
	vus := map[string]int{}
	for _, g := range groupesAgent {
		for _, n := range g.Noms {
			vus[n]++
		}
	}
	for _, ch := range champsAgent {
		if vus[ch.Nom] != 1 {
			t.Errorf("%s : %d fois", ch.Nom, vus[ch.Nom])
		}
		delete(vus, ch.Nom)
	}
	if len(vus) > 0 {
		t.Errorf("champs inconnus : %v", vus)
	}
}

// Un champ vide montre la valeur utilisée et d'où elle vient.
func TestConfigAgentsHeritage(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "nas", "win")
	b.executer(t, `UPDATE machines SET groupe = 'dns' WHERE nom = 'nas'`)
	b.executer(t, `UPDATE machines SET capacites = 'surveillance,checks,sauvegardes' WHERE nom = 'win'`)
	b.executer(t, `INSERT INTO reglages(cle, valeur, modifie_le) VALUES ('config_agent:groupe:dns', '{"intervalle":"20s","logs_debit":50}', 1),
		('config_agent:defaut', '{"intervalle":"45s","tampon_metriques":16777216,"systemd":false}', 1), ('config_agent:groupe:parti', '{"journal":false}', 1)`)
	c, secret := b.premierAdmin("admin", mdpAdmin)
	champ := func(x, nom string) string {
		_, s, _ := strings.Cut(x, `<div class="champ-agent"><label for="ag-`+nom+`">`)
		s, _, _ = strings.Cut(s, `<div class="champ-agent">`)
		return s
	}
	_, x, _ := b.get(c, "/settings/agents?portee=machine:1")
	for nom, voulus := range map[string][]string{
		"intervalle":       {`placeholder="20s"`, "réglé pour le groupe dns"},
		"tampon_metriques": {`placeholder="16"`, "réglé dans « Par défaut »"},
		"tampon_logs":      {`placeholder="4"`, "défaut de l&#39;agent"},
		"systemd":          {"non (hérité)"},
		"logs_debit":       {`placeholder="50"`},
		"proxy":            {"réglage de la machine (agent.conf)"},
		"exclure_types_fs": {"Voir la valeur entière", "squashfs"},
	} {
		pageContient(t, champ(x, nom), voulus, nil)
	}
	pageContient(t, x, []string{`<option value="machine:1" selected>nas</option>`, `<option value="groupe:dns">dns · réglée</option>`, "Groupe parti · réglée"}, []string{"réglé ici ;"})
	// Windows : pas de systemd, quoi que dise l'agent Linux.
	b.executer(t, `DELETE FROM reglages WHERE cle = 'config_agent:defaut'`)
	_, x, _ = b.get(c, "/settings/agents?portee=machine:2")
	pageContient(t, champ(x, "systemd"), []string{"non (hérité)"}, nil)
	_, x, _ = b.get(c, "/settings/agents")
	pageContient(t, champ(x, "systemd"), []string{"oui (hérité)"}, nil)

	// Tampon donné en Mio, enregistré en octets ; relu en Mio.
	envoyer := func(v url.Values) string {
		b.h.avancer(31 * time.Second)
		v.Set("csrf", b.csrf(c, "/settings/agents"))
		v.Set("portee", "defaut")
		v.Set("code", b.code(secret))
		b.post(c, "/settings/agents", v)
		_, p, _ := b.get(c, "/settings/agents")
		return p
	}
	x = envoyer(url.Values{"tampon_metriques": {"16"}, "journal": {"non"}})
	var doc string
	_ = b.db.QueryRow(`SELECT valeur FROM reglages WHERE cle = 'config_agent:defaut'`).Scan(&doc)
	if !strings.Contains(doc, `"tampon_metriques":16777216`) || !strings.Contains(champ(x, "tampon_metriques"), `value="16"`) {
		t.Errorf("tampon : %s", doc)
	}
	pageContient(t, x, []string{"1 réglé ici"}, nil)
	// Valeur refusée : rien n'est perdu, le proxy n'est pas gardé.
	x = envoyer(url.Values{"tampon_metriques": {"200"}, "intervalle": {"15s"}, "journal": {"non"}, "proxy": {"http://u:motdepasse@x:1"}})
	pageContient(t, x, []string{"de 1 à 64", `value="200"`, `value="15s"`}, []string{"motdepasse"})
	pageContient(t, champ(x, "journal"), []string{`<option value="non" selected>`}, nil)
}

// Projets sans problème repliés, à partir de trois.
func TestProjetsReplies(t *testing.T) {
	ligne := func(projet, nom string, pb bool) ligneConteneur {
		return ligneConteneur{Machine: "vm", Projet: projet, Nom: nom, EnMarche: !pb, Probleme: pb}
	}
	ls := []ligneConteneur{ligne("a", "a1", true), ligne("b", "b1", false), ligne("c", "c1", false)}
	for _, g := range regrouperConteneurs(ls, false) {
		if g.Replie {
			t.Errorf("%s replié avec deux projets calmes", g.Projet)
		}
	}
	for _, n := range []string{"d1", "d2", "d3", "d4", "d5"} {
		ls = append(ls, ligne("d", n, false))
	}
	for _, g := range regrouperConteneurs(ls, false) {
		if g.Replie != (g.Projet != "a") || g.NbCaches() != 0 {
			t.Errorf("%s : replié %v, %d cachés", g.Projet, g.Replie, g.NbCaches())
		}
		if g.Projet == "d" && g.Apercu() != "d1, d2, d3, d4, …" {
			t.Errorf("aperçu : %s", g.Apercu())
		}
	}
}

// Consommation : réglages ouverts seulement s'il manque quelque chose.
func TestPuissanceAbsente(t *testing.T) {
	v := vueEnergie{Sources: []sourceEnergie{{}}}
	if v.PuissanceAbsente() {
		t.Error("rien ne manque")
	}
	v.Sources[0].SansNominal = true
	if !v.PuissanceAbsente() {
		t.Error("puissance absente")
	}
}

func TestSauvegardesARegarderAccord(t *testing.T) {
	for n, voulu := range map[int]string{1: "1 sauvegarde à regarder", 3: "3 sauvegardes à regarder"} {
		if got := accorderTexteL(i18n.FR, i18n.Tf(i18n.FR, "%d sauvegarde(s) à regarder", n)); got != voulu {
			t.Error(got)
		}
	}
}

// Les textes de la page qui viennent du code Go sont traduits.
func TestGroupesAgentEnAnglais(t *testing.T) {
	for _, g := range groupesAgent {
		for _, x := range []string{g.Titre, g.Aide} {
			if x != "Logs" && i18n.T(i18n.EN, x) == x {
				t.Errorf("sans traduction : %q", x)
			}
		}
	}
	for _, ch := range champsAgent {
		if ch.Titre != "Logs Docker" && i18n.T(i18n.EN, ch.Titre) == ch.Titre {
			t.Errorf("sans traduction : %q", ch.Titre)
		}
	}
}
