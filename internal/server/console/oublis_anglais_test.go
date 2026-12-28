// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"mirador-stack/internal/i18n"
)

// Trafic web en anglais (SPEC § 509) : « 20.8 MB » et « 1.1 % », jamais
// « 20,8 Mo » ni « 1,1 % ». En français, rien ne change.
func TestTraficWebValeursEnAnglais(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	b.machinesApprouvees(t, "vps", "web1")
	b.metriquesSimulees(t, seriesTraficWebTest())
	v := url.Values{"csrf": {b.csrf(cl, "/settings/features")}, "action": {"fonctions"}, "module_docker": {"1"}, "module_trafic_web": {"1"}}
	if code, _, _ := b.post(cl, "/settings/features", v); code != http.StatusSeeOther {
		t.Fatalf("module : %d", code)
	}
	texteDe := func(chemin string) string {
		t.Helper()
		code, corps, _ := b.get(cl, chemin)
		if code != http.StatusOK {
			t.Fatalf("%s : %d", chemin, code)
		}
		_, corps, _ = strings.Cut(corps, "<main")
		corps = reScript.ReplaceAllString(corps, " ")
		return strings.Join(strings.Fields(reBalise.ReplaceAllString(corps, " ")), " ")
	}
	virguleFR := regexp.MustCompile(`\d,\d{1,2}\b[^.]`)
	uniteFR := regexp.MustCompile(`\d (Ko|Mo|Go|To|octets?)\b`)
	fr := texteDe("/web-traffic?periode=1h")
	if !virguleFR.MatchString(fr) || !uniteFR.MatchString(fr) {
		t.Fatalf("français : virgule et « Mo » attendus : %.600s", fr)
	}
	b.post(cl, "/account/language", url.Values{"csrf": {b.csrf(cl, "/account")}, "langue": {"en"}, "retour": {"/"}})
	for _, chemin := range []string{"/web-traffic?periode=1h", "/web-traffic?periode=24h", "/web-traffic/sources"} {
		en := texteDe(chemin)
		for _, re := range []*regexp.Regexp{virguleFR, uniteFR} {
			if x := re.FindAllString(en, 5); x != nil {
				t.Errorf("%s : écrit à la française : %q", chemin, x)
			}
		}
	}
}

func TestAuditCaracteresEnAnglais(t *testing.T) {
	for fr, en := range map[string]string{"37 caractères": "37 characters", "mes caractères": "mes caractères"} {
		if x := valeurAuditL(i18n.EN, fr); x != en {
			t.Errorf("%q : %q", fr, x)
		}
	}
}

// Statuts gardés sans accents en base (« echec », « en_file ») : montrés en
// clair, en français comme en anglais.
func TestStatutsEnClair(t *testing.T) {
	for _, s := range append([]string{"demandee", "en_cours"}, statutsEnvoi...) {
		x := motTechnique(s)
		if strings.Contains(x, "_") || x == "Echec" || x == "Demandee" || !i18n.Connu(x) && x != "OK" {
			t.Errorf("%q affiché %q", s, x)
		}
	}
}

func TestNombreCourt(t *testing.T) {
	for v, attendu := range map[float64]string{0: "0", 2.54: "2,5", 823: "823", 1029: "1\u202f029", 9999.7: "10\u202f000", 24100: "24 k", 1.23e6: "1,2 M"} {
		if x := nombreCourt(v); x != attendu {
			t.Errorf("%v : %q, attendu %q", v, x, attendu)
		}
	}
}

// Textes des règles et des tableaux livrés : avec leurs accents (« Memoire
// utilisee a 92 % » partait tel quel dans les alertes, SPEC § 509).
func TestTextesLivresAvecAccents(t *testing.T) {
	sans := regexp.MustCompile(`(?i)\b(memoire|systeme|reseau|cable|eteinte?|debranche|equipement|deconnecte|controleur|redemarre|degres|negociation|utilisee|etats?|dela|refusees|etre|verifier|emetteurs|arrete|degradee?|reduites|sante|prevoir|defectueux|donnee|premiere|usee|proteges|requetes|recues?|envoye|ecriture|evenements|frequents|declenche|disparait|echouer)\b|(rempli|pleine?|utilisée|charg[eé]|\}\}\)?) a \{\{ \$value \| humanize|[Mm]ises? a jour`)
	accolades := regexp.MustCompile(`\{\{.*?\}\}`)
	textes := map[string]bool{"resume": true, "description": true, "legende": true, "texte": true, "titre": true, "ignores": true}
	var lire func(f, cle string, v any)
	lire = func(f, cle string, v any) {
		switch x := v.(type) {
		case map[string]any:
			for k, y := range x {
				lire(f, k, y)
			}
		case []any:
			for _, y := range x {
				lire(f, cle, y)
			}
		case string:
			// « La grappe RAID … a 1 disque manquant » : verbe avoir.
			if textes[cle] && !strings.HasPrefix(x, "La grappe RAID") && (sans.MatchString(accolades.ReplaceAllString(x, " ")) || sans.MatchString(x) && strings.Contains(x, " a {{")) {
				t.Errorf("%s : accents oubliés : %q", filepath.Base(f), x)
			}
		}
	}
	n := 0
	for _, motif := range []string{"tableaux/*.json", "../modeles/fournis/*.json"} {
		l, _ := filepath.Glob(motif)
		for _, f := range l {
			b, err := os.ReadFile(f)
			var v any
			if err == nil {
				err = json.Unmarshal(b, &v)
			}
			if err != nil {
				t.Fatal(f, err)
			}
			lire(f, "", v)
			n++
		}
	}
	if n < 20 {
		t.Fatalf("%d fichiers lus", n)
	}
}
