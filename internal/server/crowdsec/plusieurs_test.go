// SPDX-License-Identifier: GPL-3.0-or-later

package crowdsec

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/crowdsec/fausselapi"
)

// deuxieme : un autre CrowdSec, avec les mêmes numéros que le premier.
func deuxieme(t *testing.T, s *Suivi) *fausselapi.Serveur {
	t.Helper()
	faux := &fausselapi.Serveur{Blanches: map[string]string{"192.0.2.240": "ami"}}
	srv := httptest.NewTLSServer(faux)
	t.Cleanup(srv.Close)
	k, err := LireConfig(t.Context(), s.Reglages)
	if err != nil {
		t.Fatal(err)
	}
	r := k.Serveurs[0]
	r.ID, r.Nom, r.Adresse = 2, "maison", srv.URL
	k.Serveurs, k.Dernier = append(k.Serveurs, r), 2
	garderConfig(t, s, k)
	return faux
}

func garderConfig(t *testing.T, s *Suivi, k Config) {
	t.Helper()
	b, _ := json.Marshal(k)
	if _, err := s.Reglages.Exec(`UPDATE reglages SET valeur = ? WHERE cle = ?`, string(b), CleReglage); err != nil {
		t.Fatal(err)
	}
}

func TestPlusieursCrowdsec(t *testing.T) {
	s, un := banc(t)
	deux := deuxieme(t, s)
	t0 := time.Now()
	un.Ajouter(fausselapi.Alerte{T: t0.Add(-time.Minute), Scenario: "a", Machine: "vps", Valeur: "192.0.2.1", Decisions: []fausselapi.Decision{{Fin: t0.Add(time.Hour)}}})
	deux.Ajouter(fausselapi.Alerte{T: t0.Add(-time.Minute), Scenario: "b", Machine: "nas", Valeur: "192.0.2.1", Decisions: []fausselapi.Decision{{Fin: t0.Add(9 * time.Hour)}}})
	deux.Ajouter(fausselapi.Alerte{T: t0.Add(-time.Minute), Scenario: "b", Machine: "nas", Valeur: "192.0.2.2"})
	tour(t, s, t0)
	compter := func(serveur int64) int {
		n, _, _, err := s.Total(t.Context(), Filtre{Serveur: serveur})
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if compter(0) != 3 || compter(1) != 1 || compter(2) != 2 {
		t.Fatalf("alertes : %d, %d, %d", compter(0), compter(1), compter(2))
	}
	l, _ := s.Alertes(t.Context(), Filtre{Serveur: 2}, 0, 9)
	if l[0].Serveur() != 2 || l[0].ID <= parServeur {
		t.Errorf("numéro %d, CrowdSec %d", l[0].ID, l[0].Serveur())
	}
	if d := s.Active("192.0.2.1", t0); d == nil || d.Serveur() != 2 || len(s.Actives(t0)) != 2 {
		t.Errorf("la plus longue gagne : %+v", d)
	}
	r, err := LireRequete("serveur:maison", Contexte{Lieu: DansAlertes, Serveurs: map[int64]string{1: "bureau", 2: "maison"}})
	if err != nil {
		t.Fatal(err)
	}
	if n, _, _, _ := s.Total(t.Context(), Filtre{Requete: r}); n != 2 {
		t.Errorf("recherche par CrowdSec : %d", n)
	}
	noms := map[string]float64{}
	s.Series(func(nom string, v float64, etq ...string) { noms[nom+" "+strings.Join(etq, "=")] = v })
	if noms["mirador_crowdsec_bannissements serveur=maison"] != 1 || noms["mirador_crowdsec_alertes_heure serveur=maison"] != 2 {
		t.Errorf("séries : %v", noms)
	}

	// Bannir partout, ou dans un seul. Une liste blanche quelque part : nulle part.
	m := func(ip string) Mesure {
		a := netip.MustParseAddr(ip)
		return Mesure{netip.PrefixFrom(a, a.BitLen()), "captcha", "essai", time.Hour}
	}
	nb := func(f *fausselapi.Serveur) int { f.Mu.Lock(); defer f.Mu.Unlock(); return len(f.Alertes) }
	a, b := nb(un), nb(deux)
	if err := s.Bannir(t.Context(), 0, m("192.0.2.240"), t0); err == nil || !strings.HasPrefix(err.Error(), "maison : ") || nb(un) != a {
		t.Errorf("liste blanche de l'autre : %v", err)
	}
	if err := errors.Join(s.Bannir(t.Context(), 0, m("192.0.2.60"), t0), s.Bannir(t.Context(), 1, m("192.0.2.61"), t0)); err != nil {
		t.Fatal(err)
	}
	if nb(un) != a+2 || nb(deux) != b+1 || s.Active("192.0.2.61", t0).Genre != "captcha" {
		t.Errorf("bannis : %d et %d de plus", nb(un)-a, nb(deux)-b)
	}
	if s.Bannir(t.Context(), 7, m("192.0.2.62"), t0) == nil || s.Bannir(t.Context(), 0, Mesure{m("192.0.2.62").Cible, "effacer", "x", time.Hour}, t0) == nil {
		t.Error("CrowdSec ou mesure inconnus acceptés")
	}

	// L'un en panne : l'autre est lu, et on y débannit.
	un.Mu.Lock()
	un.Panne = 502
	un.Mu.Unlock()
	if e := tour(t, s, t0.Add(time.Minute)); e.Erreur == "" || s.Etats()[1].Erreur != "" || s.Etats()[1].Le.Unix() != t0.Add(time.Minute).Unix() {
		t.Errorf("panne : %+v", e)
	}
	n, err := s.Debannir(t.Context(), "192.0.2.60")
	if n != 1 || err == nil || !strings.Contains(err.Error(), "127.0.0.1 : ") {
		t.Errorf("débanni : %d %v", n, err)
	}
	un.Mu.Lock()
	un.Panne = 0
	un.Mu.Unlock()
	if n, err := s.Debannir(t.Context(), "192.0.2.61"); n != 1 || err != nil {
		t.Errorf("débanni : %d %v", n, err)
	}

	// Retiré : ses alertes partent, celles de l'autre restent.
	k, _ := LireConfig(t.Context(), s.Reglages)
	k.Serveurs = k.Serveurs[:1]
	garderConfig(t, s, k)
	if err := s.Retirer(t.Context(), 2); err != nil {
		t.Fatal(err)
	}
	if compter(2) != 0 || compter(1) == 0 || len(s.Etats()) != 1 {
		t.Errorf("après le retrait : %d et %d", compter(1), compter(2))
	}
}

func TestEffacerCrowdsec(t *testing.T) {
	s, faux := banc(t)
	t0 := time.Now()
	libre := faux.Ajouter(fausselapi.Alerte{T: t0.Add(-time.Hour), Scenario: "a", Valeur: "192.0.2.1"})
	bannie := faux.Ajouter(fausselapi.Alerte{T: t0.Add(-time.Hour), Scenario: "a", Valeur: "192.0.2.2", Decisions: []fausselapi.Decision{{Fin: t0.Add(time.Hour)}}})
	partie := faux.Ajouter(fausselapi.Alerte{T: t0.Add(-2 * time.Hour), Scenario: "a", Valeur: "192.0.2.3"})
	tour(t, s, t0)
	restent := func() int {
		n, _, _, _ := s.Total(t.Context(), Filtre{})
		return n
	}
	if n, err := s.Effacer(t.Context(), []int64{libre, bannie}, t0); n != 0 || !errors.Is(err, errEncoreBannie) || restent() != 3 {
		t.Errorf("encore bannie : %d %v", n, err)
	}
	faux.Mu.Lock()
	faux.Mefiant = true
	faux.Mu.Unlock()
	if n, err := s.Effacer(t.Context(), []int64{libre}, t0); n != 0 || !errors.Is(err, errPasConfiance) || restent() != 3 {
		t.Errorf("adresse sans confiance : %d %v", n, err)
	}
	faux.Mu.Lock()
	faux.Mefiant = false
	// CrowdSec reparti de zéro : même numéro, autre alerte. Elle ne doit pas partir.
	for i := range faux.Alertes {
		if faux.Alertes[i].ID == partie {
			faux.Alertes[i].Valeur = "192.0.2.99"
		}
	}
	faux.Mu.Unlock()
	if n, err := s.Effacer(t.Context(), []int64{libre, partie, 999}, t0); n != 2 || err != nil || restent() != 1 {
		t.Errorf("effacées : %d %v, reste %d", n, err, restent())
	}
	faux.Mu.Lock()
	defer faux.Mu.Unlock()
	if len(faux.Alertes) != 2 || !slices.ContainsFunc(faux.Alertes, func(a fausselapi.Alerte) bool { return a.Valeur == "192.0.2.99" }) {
		t.Errorf("dans CrowdSec : %+v", faux.Alertes)
	}
}

func TestRecherche(t *testing.T) {
	s, faux := banc(t)
	t0 := time.Now()
	jour := func(n int) string { return t0.UTC().AddDate(0, 0, n).Format("2006-01-02") }
	ban := func() []fausselapi.Decision { return []fausselapi.Decision{{Fin: t0.Add(time.Hour)}} }
	faux.Ajouter(fausselapi.Alerte{T: t0.Add(-time.Minute), Scenario: "crowdsecurity/ssh-bf", Machine: "vps", Valeur: "192.0.2.1", Pays: "FR", AS: "Hébergeur Un", N: 6, Decisions: ban()})
	faux.Ajouter(fausselapi.Alerte{T: t0.Add(-time.Minute), Scenario: "crowdsecurity/ssh-slow-bf", Machine: "nas", Valeur: "192.0.2.200", Pays: "DE", AS: "Autre", N: 60})
	faux.Ajouter(fausselapi.Alerte{T: t0.Add(-time.Minute), Scenario: "moi/100%_web", Machine: "web", Valeur: "2001:db8::5", N: 1,
		Evenements: []map[string]string{{"target_fqdn": "www.example.org"}}, Decisions: []fausselapi.Decision{{Fin: t0.Add(30 * time.Hour), Genre: "captcha", Origine: "cscli"}}})
	faux.Ajouter(fausselapi.Alerte{T: t0.Add(-time.Minute), Scenario: "manual", Machine: "vps", Valeur: "203.0.113.0/24", Portee: "Range", Pays: "FR", N: 1, Decisions: ban()})
	tour(t, s, t0)
	k := Contexte{Serveurs: map[int64]string{1: "bureau"}, Pays: func(n string) []string {
		if n == "allemagne" {
			return []string{"DE"}
		}
		return nil
	}}
	for texte, x := range map[string][2]string{ // alertes et bannissements trouvés : 1 à 4
		"":                                  {"1234", "134"},
		"ssh":                               {"12", "1"},
		"SSH -slow":                         {"1", "1"},
		"ssh vps":                           {"1", "1"},
		"ssh OU web":                        {"123", "13"},
		"pays:FR":                           {"14", "14"},
		"pays:(fr OU de) SAUF machine:nas":  {"14", "14"},
		"pays:allemagne":                    {"2", ""},
		"pays:nulle_part":                   {"", ""},
		`pays:""`:                           {"3", "3"},
		"scenario=ssh-bf":                   {"", ""},
		"scenario=crowdsecurity/SSH-bf":     {"1", "1"},
		"scenario<>crowdsecurity/ssh-bf":    {"234", "34"},
		"%_":                                {"3", "3"},
		"ip:192.0.2.0/25":                   {"1", "1"},
		"203.0.113.9":                       {"4", "4"},
		"2001:db8::5":                       {"3", "3"},
		"mesure:captcha":                    {"3", "3"},
		"origine:cscli OU origine:crowdsec": {"134", "134"},
		"serveur:bur":                       {"1234", "134"},
		"serveur:ailleurs":                  {"", ""},
		"date>=" + jour(-1) + " date<=" + jour(0): {"1234", "134"},
		"date<" + jour(-1):                        {"", ""},
		`"Hébergeur Un"`:                          {"1", "1"},
		"(ssh (vps OR nas)) AND NOT pays:DE":      {"1", "1"},
		"(ssh OU web) -(nas OU web)":              {"1", "1"},
		"' OR 1=1":                                {"1234", ""}, // une apostrophe est dans chaque message
		"evenements>5 evenements<=6":              {"1", "!"},
		"cible:example.org":                       {"3", "!"},
		"bannie:non":                              {"2", "!"},
		"simulee:oui":                             {"", "!"},
		`mesure:""`:                               {"2", ""},
		"fin>" + jour(1):                          {"!", ""},
	} {
		if strings.HasPrefix(texte, "fin>") && t0.UTC().Hour() >= 18 { // 30 heures plus tard
			x[1] = "3"
		}
		rang := map[string]string{"192.0.2.1": "1", "192.0.2.200": "2", "2001:db8::5": "3", "203.0.113.0/24": "4"}
		for i, lieu := range []Lieu{DansAlertes, DansBans} {
			k.Lieu = lieu
			r, err := LireRequete(texte, k)
			if err != nil {
				if x[i] != "!" {
					t.Errorf("%q : %v", texte, err)
				}
				continue
			}
			var l []string
			if lieu == DansAlertes {
				as, err := s.Alertes(t.Context(), Filtre{Requete: r}, 0, 9)
				if err != nil {
					t.Fatalf("%q : %v", texte, err)
				}
				for _, a := range as {
					l = append(l, rang[a.Valeur])
				}
			} else {
				for _, d := range s.Actives(t0) {
					if r.Garde(&d) {
						l = append(l, rang[d.Valeur])
					}
				}
			}
			slices.Sort(l)
			if v := strings.Join(l, ""); v != x[i] {
				t.Errorf("%q (lieu %d) : %q, %q attendu", texte, lieu, v, x[i])
			}
		}
	}
	k.Lieu = DansAlertes
	for texte, dit := range map[string]string{
		"(ssh": "pas fermée", "ssh)": "sans avoir été ouverte", "OU ssh": "il manque", "ssh OU": "il manque", "()": "il manque", `"ssh`: "guillemet", "pay:FR": "champ inconnu", "pays:": "manque une valeur",
		"evenements>beaucoup": "pas un nombre", "date:hier": "pas une date", "bannie:peut-être": "oui ou non", "pays>FR": "nombres et aux dates", "SAUF": "après SAUF",
		strings.Repeat("(", 30): "trop de parenthèses", strings.Repeat("a ", 60): "quarante", strings.Repeat("a", 600): "trop longue",
	} {
		if _, err := LireRequete(texte, k); err == nil || !strings.Contains(err.Error(), dit) {
			t.Errorf("%q : %v", raccourcir(texte), err)
		}
	}
}

// Aucun texte ne fait planter la lecture ni le SQL.
func FuzzRecherche(f *testing.F) {
	for _, x := range []string{`pays:(FR OU "a b") -x`, `date>=2026-12-24`, `((a)`, `é:ü=`, `"`, `NOT NOT -`, `ip:::1/200`} {
		f.Add(x)
	}
	f.Fuzz(func(t *testing.T, x string) {
		for _, l := range []Lieu{DansAlertes, DansBans} {
			r, err := LireRequete(x, Contexte{Lieu: l})
			if err != nil || r == nil {
				continue
			}
			r.Garde(&Decision{})
			if s, args := r.sql(); strings.Count(s, "?") != len(args) {
				t.Errorf("%q : %s, %d paramètres", x, s, len(args))
			}
		}
	})
}

const pageMesures = `# HELP cs_parser_hits_total x
# TYPE cs_parser_hits_total counter
cs_parser_hits_total{source="/var/log/auth.log",type="syslog"} 1000
cs_parser_hits_ok_total{acquis_type="syslog",source="/var/log/auth.log",type="syslog"} 400
cs_parser_hits_ko_total{acquis_type="syslog",source="/var/log/auth.log",type="syslog"} 600
cs_bucket_poured_total{name="crowdsecurity/ssh-bf",source="/var/log/auth.log",type="syslog"} 30
cs_bucket_poured_total{name="crowdsecurity/ssh-slow-bf",source="/var/log/auth.log",type="syslog"} 20
cs_bucket_overflowed_total{name="crowdsecurity/ssh-bf"} 5
cs_lapi_bouncer_requests_total{bouncer="traefik",method="GET",route="/v1/decisions/stream"} 12
cs_active_decisions{action="ban",origin="CAPI",reason="ssh:bruteforce"} 15000
cs_active_decisions{action="ban",origin="CAPI",reason="http:scan"} 5000
cs_capi_last_pull_timestamp 1.7986e+09
cs_machines_last_heartbeat_timestamp{machine="vps \"1\", {a}"} 1.7986e+09
autre_chose{x="y"} 3
`

func TestMesures(t *testing.T) {
	v, listes, err := analyserMesures(strings.NewReader(pageMesures))
	if err != nil {
		t.Fatal(err)
	}
	for cle, n := range map[cleMes]valeursMes{
		{TabSource, "syslog · /var/log/auth.log"}: {1000, 400, 600, 50}, {TabScenario, "crowdsecurity/ssh-bf"}: {5, 30}, {TabBouncer, "traefik"}: {12},
		{TabDecision, "CAPI · ban"}: {20000}, {TabMachine, `vps "1", {a}`}: {0, 1.7986e9},
	} {
		if v[cle] != n {
			t.Errorf("%v : %v, %v attendu", cle, v[cle], n)
		}
	}
	if listes.Unix() != 1798600000 {
		t.Error("listes communautaires", listes)
	}
	for _, x := range []string{"", "<html>", `cs_parser_hits_total{source="a`, "cs_parser_hits_total x", "go_gc 1"} {
		if _, _, err := analyserMesures(strings.NewReader(x)); err == nil {
			t.Errorf("%q accepté", x)
		}
	}

	// Lues toutes les cinq minutes ; la dernière heure, même après un redémarrage.
	s, faux := banc(t)
	k, _ := LireConfig(t.Context(), s.Reglages)
	adresse, err := AdresseMesures(k.Serveurs[0].Adresse, true)
	if err != nil {
		t.Fatal(err)
	}
	k.Serveurs[0].Mesures = []string{adresse, "https://127.0.0.1:1/metrics"}
	garderConfig(t, s, k)
	poser := func(x string) { faux.Mu.Lock(); faux.Mesures = x; faux.Mu.Unlock() }
	poser(pageMesures)
	t0 := time.Now()
	tour(t, s, t0)
	m := s.Mesures()[1]
	if len(m) != 2 || m[0].Erreur != "" || m[0].Depuis != 0 || m[1].Erreur == "" || m[1].Tableaux != nil {
		t.Fatalf("premier relevé : %+v", m)
	}
	if e := s.Etat(); e.Erreur != "" {
		t.Error("une page de mesures en panne n'est pas une panne de CrowdSec", e.Erreur)
	}
	poser(strings.Replace(pageMesures, "} 1000", "} 1700", 1))
	tour(t, s, t0.Add(time.Minute)) // trop tôt
	if s.Mesures()[1][0].Depuis != 0 {
		t.Error("relu trop tôt")
	}
	tour(t, s, t0.Add(10*time.Minute))
	if l := s.Mesures()[1][0].Tableaux[TabSource][0]; l.Recent[0] != 700 || l.Total[0] != 1700 {
		t.Errorf("dernière heure : %+v", l)
	}
	poser(strings.Replace(pageMesures, "} 1000", "} 9", 1))
	tour(t, s, t0.Add(20*time.Minute))
	if l := s.Mesures()[1][0].Tableaux[TabSource][0]; l.Recent[0] != 9 {
		t.Errorf("CrowdSec redémarré : %+v", l)
	}
	poser("")
	tour(t, s, t0.Add(30*time.Minute))
	if x := s.Mesures()[1][0]; x.Erreur == "" || x.Le.Unix() != t0.Add(20*time.Minute).Unix() || len(x.Tableaux) == 0 {
		t.Errorf("en panne, les derniers chiffres restent : %+v", x)
	}
}

// Une heure de recul, avec peu de relevés gardés.
func TestRelevesGardes(t *testing.T) {
	var y sonde
	t0 := time.Now()
	for i := range 60 {
		le := t0.Add(time.Duration(i) * rythmeMesures)
		y.garder(releve{le: le})
		n := len(y.releves)
		if recul := le.Sub(y.releves[0].le); !y.releves[n-1].le.Equal(le) || n > 6 || i >= 12 && (recul < couvreMesures || recul >= couvreMesures+ecartReleves) {
			t.Errorf("relevé %d : %d gardés, recul %s", i, n, recul)
		}
	}
}

// TestMesuresReelles : MESURES_REELLES=http://127.0.0.1:6060/metrics.
func TestMesuresReelles(t *testing.T) {
	a := os.Getenv("MESURES_REELLES")
	if a == "" {
		t.Skip("MESURES_REELLES absent")
	}
	x := (&sonde{client: http.DefaultClient}).lire(t.Context(), a, time.Now())
	if x.Erreur != "" || len(x.Tableaux) == 0 {
		t.Fatalf("%+v", x)
	}
	t.Logf("%+v", x)
}
