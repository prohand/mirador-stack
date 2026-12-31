// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"math"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/i18n"
	essais "mirador-stack/internal/sondes"
)

// Tests de la SPEC § 570 : noms d'auteurs, dates, messages, sites, Internet.

// Un auteur est écrit « admin », jamais « web:admin », dans toutes les pages.
func TestAuteursLisibles(t *testing.T) {
	// Déjà nettoyé par le code Go, ou autre chose qu'un auteur.
	permis := map[string]bool{
		"gabarits/pages/logs-alertes.html .Par": true, // logs_alertes.go
		"gabarits/pages/incident.html .Qui":     true, // incidents.go
		"gabarits/pages/mail.html $g.P.Par":     true, // « par jour »
		"gabarits/pages/domaine.html $n.Par":    true, // prix par an
		"gabarits/pages/impact.html .Par.Avec":  true, // cause de l'arrêt
		"gabarits/pages/audit.html .Qui":        true, // au survol : le nom exact du journal
	}
	re := regexp.MustCompile(`\{\{(?:t |tf "[^"]*"[^}]*? )?([$.\w]*\.(?:Par|Qui|Auteur|AcquitteePar|CreePar|PriseEnCharge)(?:\.\w+)?)\}\}`)
	for f, s := range gabaritsPages(t) {
		for _, m := range re.FindAllStringSubmatch(s, -1) {
			if !permis[f+" "+m[1]] {
				t.Errorf("%s : %s sans quiLisible", f, m[0])
			}
		}
		// « jusqu'au dans 2 h » : une date après « jusqu'au », pas une durée.
		if m := regexp.MustCompile(`jusqu'(?:au?|à)"\}\} *\{\{quand\w+ [^}]*\}\}`).FindString(strings.ReplaceAll(s, "Jusqu", "jusqu")); m != "" {
			t.Errorf("%s : %s", f, m)
		}
	}
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "web1")
	c, _ := b.premierAdmin("admin", mdpAdmin)
	b.post(c, "/machines/web1", url.Values{"csrf": {b.csrf(c, "/machines/web1")}, "action": {"notes"}, "notes": {"En haut"}})
	for _, u := range []string{"/machines/web1", "/audit"} {
		_, corps, _ := b.get(c, u)
		if texte := regexp.MustCompile(`<[^>]*>`).ReplaceAllString(corps, " "); strings.Contains(texte, "web:admin") {
			t.Errorf("%s : « web:admin » à l'écran", u)
		}
	}
}

func TestMajusculeMessage(t *testing.T) {
	noms := []string{"nas", "edge"}
	for in, veut := range map[string]string{
		"dhcp1 : sauvegarde manuelle":  "dhcp1 : sauvegarde manuelle",
		"nas : plus signalée":          "nas : plus signalée",
		"edge n'est plus relevé":       "edge n'est plus relevé",
		"example.org : domaine ajouté": "example.org : domaine ajouté",
		"élément supprimé":             "Élément supprimé",
		"sous-réseau créé":             "Sous-réseau créé",
		"réglé.":                       "Réglé.",
		"nasal":                        "Nasal",
		"":                             "",
	} {
		if s := majusculeMessage(in, noms); s != veut {
			t.Errorf("%q → %q, attendu %q", in, s, veut)
		}
	}
}

// Une heure avec des réponses n'est jamais « aucune réponse ».
func TestInternetHeureMoitiePerdue(t *testing.T) {
	debut := time.Date(2026, 12, 7, 1, 0, 0, 0, time.UTC)
	m := map[int64]mesureHeure{
		debut.Unix():                    {0.5, 0, 5},
		debut.Add(time.Hour).Unix():     {0, math.NaN(), 5},
		debut.Add(2 * time.Hour).Unix(): {1, 0.3, 0.02},
	}
	l := lienDe(i18n.FR, "col", "", []essais.Sonde{{Nom: "a", Cible: "1.1.1.1"}}, map[string]map[int64]mesureHeure{cleSonde("col", "a") + "\x001.1.1.1": m}, debut, debut.Add(2*time.Hour))
	if len(l.Pires) != 3 {
		t.Fatalf("heures : %+v", l.Pires)
	}
	if x := l.Pires[0]; !x.Muette || x.Temps != 0 {
		t.Errorf("heure sans réponse : %+v", x)
	}
	if x := l.Pires[1]; x.Muette || x.Temps != 0 || x.Perte != 0.5 {
		t.Errorf("heure à moitié perdue : %+v", x)
	}
	if x := l.Pires[2]; x.Muette || x.Temps != 20*time.Millisecond {
		t.Errorf("heure avec un temps : %+v", x)
	}
}

// « Cave » et « cave » : un seul site.
func TestSitesSansDoublonDeMajuscules(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	envoyer := func(v url.Values) string {
		v.Set("csrf", b.csrf(c, "/settings/sites"))
		v.Set("liste", "sites")
		b.post(c, "/settings/sites", v)
		_, corps, _ := b.get(c, "/settings/sites")
		return extraitMessage(corps)
	}
	envoyer(url.Values{"action": {"ajouter"}, "valeur": {"Cave"}})
	if m := envoyer(url.Values{"action": {"ajouter"}, "valeur": {"cave"}}); !strings.Contains(m, "Cave") || !strings.Contains(m, "existe déjà") {
		t.Errorf("doublon accepté : %s", m)
	}
	envoyer(url.Values{"action": {"ajouter"}, "valeur": {"bureau"}})
	if m := envoyer(url.Values{"action": {"renommer"}, "valeur": {"bureau"}, "nouveau": {"cave"}}); !strings.Contains(m, "Cave") || !strings.Contains(m, "Fusionner") {
		t.Errorf("renommage sans demander la fusion : %s", m)
	}
	n := 0
	for _, x := range b.c.lireListes(t.Context()).Sites {
		n += b2i(strings.EqualFold(x, "cave"))
	}
	if n != 1 {
		t.Errorf("%d sites « cave »", n)
	}
	if x := dejaEcrit([]string{"Cave", "cave"}, "cave"); x != "cave" {
		t.Errorf("écriture exacte d'abord : %q", x)
	}
	if x := dejaEcrit([]string{"Cave"}, "caveau"); x != "" {
		t.Errorf("autre nom : %q", x)
	}
}

// Chaque action dit ce qui a été enregistré, jamais « Fait » seul.
func TestMessagesPrecis(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "web1", "nas")
	c, secret := b.premierAdmin("admin", mdpAdmin)
	for _, x := range []struct {
		page string
		v    url.Values
		veut string
	}{
		{"/machines/web1", url.Values{"action": {"etiquettes"}, "site": {""}, "env": {""}, "groupe": {""}}, "Site, type et groupe enregistrés"},
		{"/mute", url.Values{"action": {"dependance"}, "enfant_texte": {"machine:web1"}, "parent_texte": {"nas"}}, "Dépendance enregistrée"},
		{"/mute", url.Values{"action": {"inhibition"}, "source": {`{alertname="A"}`}, "cible": {`{alertname="B"}`}, "mode_cible": {"avance"}, "egales": {"instance"}}, "Règle de silence enregistrée"},
		{"/updates", url.Values{"action": {"fenetre"}, "debut": {"02:00"}, "fin": {"04:00"}, "fuseau": {"Europe/Paris"}, "active": {"1"}}, "Fenêtre de mise à jour enregistrée"},
	} {
		b.h.avancer(31 * time.Second)
		x.v.Set("csrf", b.csrf(c, x.page))
		x.v.Set("code", b.code(secret))
		b.post(c, x.page, x.v)
		_, corps, _ := b.get(c, x.page)
		if m := extraitMessage(corps); !strings.Contains(m, x.veut) {
			t.Errorf("%s %s : %s", x.page, x.v.Get("action"), m)
		}
	}
}
