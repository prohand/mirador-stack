// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"encoding/json"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/prometheus/prometheus/model/labels"

	"mirador-stack/internal/server/alertes"
)

// SPEC § 445 : au-delà de la plus grande borne, « > 2,5 s » ; agents pas
// tous à jour : pas de « > 30 s » inventé.
func TestQuantilePlus(t *testing.T) {
	inf := math.Inf(1)
	for nom, c := range map[string]struct {
		s     map[float64]float64
		v     float64
		plus  bool
		texte string
	}{
		"ancien agent":    {map[float64]float64{1: 0, 2.5: 0, inf: 10}, 2.5, true, "> 2,5 s"},
		"nouvel agent":    {map[float64]float64{2.5: 0, 5: 0, 10: 0, 30: 0, inf: 10}, 30, true, "> 30 s"},
		"entre 5 et 10":   {map[float64]float64{2.5: 0, 5: 0, 10: 10, 30: 10, inf: 10}, 9.75, false, "9,8 s"},
		"parc mélangé":    {map[float64]float64{2.5: 80, 5: 9, 10: 10, 30: 10, inf: 100}, 2.5, true, "> 2,5 s"},
		"rapide, mélangé": {map[float64]float64{0.1: 100, 2.5: 100, 5: 10, inf: 100}, 0.095, false, "95 ms"},
	} {
		v, plus := quantilePlusTW(0.95, c.s)
		a, b := plusTW(v, plus)
		if math.Abs(v-c.v) > 1e-9 || plus != c.plus || a+" "+b != c.texte {
			t.Errorf("%s : %v %v « %s %s »", nom, v, plus, a, b)
		}
	}
}

// Minute sans requête : « calme » (zone grise ou pointillé) ; rien de relevé : un trou.
func TestCourbeCalme(t *testing.T) {
	serie := func(le string, v ...float64) alertes.Courbe {
		return alertes.Courbe{Etiquettes: labels.FromStrings("le", le), T: []int64{1000, 2000, 3000}, V: v}
	}
	j := jsonLatenceTW(&req{}, []int64{1000, 2000, 3000, 4000}, latenceTW([]alertes.Courbe{serie("2.5", 1, 0, 0), serie("+Inf", 1, 0, 1)}), nil)
	if !slices.Equal(j.Calme, []int{1}) || len(j.Series) != 2 || j.Series[1].V[1] != nil || j.Series[1].V[3] != nil {
		b, _ := json.Marshal(j)
		t.Errorf("%s", b)
	}
	if !slices.Equal(j.Series[1].AuDela, []int{2}) || *j.Series[1].V[2] != 2.5 {
		t.Errorf("au-delà : %v", j.Series[1].AuDela)
	}
}

// SPEC § 446 : format collé avec sa ligne ; la page dit que nginx n'est pas
// changé ; commandes propres à mailcow.
func TestFormatColleMailcow(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	b.machinesApprouvees(t, "mail", "web1")
	src := "docker:mailcowdockerized-nginx-mailcow-1"
	source := func(m, s string) serieTest {
		return serieTest{[]string{"__name__", "mirador_web_source_info", "instance", m, "source", s, "serveur", "nginx",
			"format", "combined", "etat", "lu", "duree", "0", "hote", "0"}, constante(1)}
	}
	b.metriquesSimulees(t, []serieTest{source("mail", src), source("web1", "docker:web")})
	b.post(cl, "/settings/features", url.Values{"csrf": {b.csrf(cl, "/settings/features")}, "action": {"fonctions"}, "module_trafic_web": {"1"}})
	_, corps, _ := b.get(cl, "/web-traffic/sources")
	for _, a := range []string{"docker compose restart nginx-mailcow", "main)?;#access_log /var/log/nginx/access.log mirador;#&#39; nginx.conf.j2 sites-default.conf.j2", "Ces lignes vont dans la configuration du serveur web"} {
		if strings.Count(corps, a) != 1 {
			t.Errorf("%q : %d fois", a, strings.Count(corps, a))
		}
	}
	if strings.Contains(corps, "Le format saisi ne sert pas") {
		t.Error("écart montré sans format saisi")
	}
	var id string
	_ = b.db.QueryRow(`SELECT id FROM machines WHERE nom = 'mail'`).Scan(&id)
	if code, _, _ := b.post(cl, "/web-traffic/format", url.Values{"csrf": {b.csrf(cl, "/web-traffic")}, "machine": {id}, "source": {src},
		"format": {`log_format mirador '$remote_addr $status $request_time $host'; access_log /var/log/nginx/access.log mirador;`}}); code != http.StatusSeeOther {
		t.Fatalf("format : %d", code)
	}
	_, corps, _ = b.get(cl, "/web-traffic/sources")
	if !strings.Contains(corps, `value="$remote_addr $status $request_time $host"`) || !strings.Contains(corps, "Le format saisi ne sert pas") {
		t.Error("format nettoyé ou avertissement absent")
	}
}

// SPEC § 447 : numéro de VLAN saisi sur un sous-réseau trouvé.
func TestVLANSaisi(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	b.ipamDonnees(t)
	csrf := b.csrf(cl, "/settings/ipam")
	b.cocherIpam(t)
	b.post(cl, "/settings/ipam", url.Values{"csrf": {csrf}, "agents": {"1"}, "libre_jours": {"30"}, "plein_pct": {"90"}, "historique_jours": {"365"}})
	const page = "/ipam/subnet?p=192.168.10.0%2F24"
	envoyer := func(p, v string) {
		t.Helper()
		b.post(cl, "/ipam/reseau", url.Values{"csrf": {b.csrf(cl, page)}, "action": {"vlan"}, "prefixe": {p}, "vlan": {v}})
	}
	for _, v := range []string{"0", "4095", "-1", "035", "x"} {
		envoyer("192.168.10.0/24", v)
	}
	envoyer("192.168.99.0/24", "35") // inconnu de l'IPAM
	envoyer("192.168.10.1/24", "35") // pas l'adresse du réseau
	if n := b.nbAudit("ipam_reseau_vlan"); n != 0 {
		t.Fatalf("%d saisie(s) invalide(s) acceptée(s)", n)
	}
	envoyer("192.168.10.0/24", "35")
	envoyer("192.168.10.0/24", "35") // inchangé
	if n := b.nbAudit("ipam_reseau_vlan"); n != 1 {
		t.Errorf("audit : %d", n)
	}
	if _, c, _ := b.get(cl, page); !strings.Contains(c, "VLAN 35 ·") {
		t.Error("page du sous-réseau : VLAN absent")
	}
	if _, c, _ := b.get(cl, "/network-map?vue=logique"); !strings.Contains(c, "VLAN 35") {
		t.Error("schéma : VLAN absent")
	}
	envoyer("192.168.10.0/24", "")
	if _, c, _ := b.get(cl, page); strings.Contains(c, "VLAN 35 ·") || b.nbAudit("ipam_reseau_vlan") != 2 {
		t.Error("retour à l'automatique")
	}
}
