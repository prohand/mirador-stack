// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/modeles"
	"mirador-stack/internal/server/notif"
	"mirador-stack/internal/server/servicesmetier"
	essais "mirador-stack/internal/sondes"
)

// Tests de la SPEC § 569 : bouton « Modifier » des sauvegardes, rapports,
// noms de règles, formulaires refusés, messages, applications.

// gabaritsPages : chaque fichier de page et son texte.
func gabaritsPages(t *testing.T) map[string]string {
	t.Helper()
	noms, err := filepath.Glob("gabarits/pages/*.html")
	if err != nil || len(noms) == 0 {
		t.Fatalf("gabarits : %v", err)
	}
	out := map[string]string{}
	for _, n := range noms {
		b, err := os.ReadFile(n)
		if err != nil {
			t.Fatal(err)
		}
		out[n] = string(b)
	}
	return out
}

// Un morceau montré par une autre page que la sienne doit dire où envoyer ses
// formulaires : sans adresse, ils partent vers la page affichée.
func TestMorceauxPartagesAvecAdresse(t *testing.T) {
	reDefine := regexp.MustCompile(`\{\{define "([^"]+)"\}\}`)
	reForme := regexp.MustCompile(`<form\b[^>]*method="post"[^>]*>`)
	pages := gabaritsPages(t)
	vus := 0
	for f, s := range pages {
		pos := reDefine.FindAllStringSubmatchIndex(s, -1)
		for i, m := range pos {
			nom := s[m[2]:m[3]]
			if nom == "contenu" {
				continue
			}
			partage := false
			for g, x := range pages {
				partage = partage || g != f && strings.Contains(x, `{{template "`+nom+`"`)
			}
			if !partage {
				continue
			}
			fin := len(s)
			if i+1 < len(pos) {
				fin = pos[i+1][0]
			}
			for _, forme := range reForme.FindAllString(s[m[1]:fin], -1) {
				vus++
				if !strings.Contains(forme, "action=") {
					t.Errorf("%s, « %s » : formulaire sans adresse : %s", f, nom, forme)
				}
			}
		}
	}
	if vus < 3 {
		t.Errorf("%d formulaire(s) partagé(s) trouvé(s) : le test ne regarde plus rien", vus)
	}
}

// « Modifier » depuis la page Sauvegardes : enregistré, puis retour sur elle.
func TestModifierDepuisSauvegardes(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "nas")
	b.executer(t, `INSERT INTO taches(cle, machine, source, nom, periode, cree_le, sauvegarde) VALUES ('nas|systemd|restic', 'nas', 'systemd', 'restic', 86400, 1, 1)`)
	b.metriquesSimulees(t, nil)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(c, "/backups")
	forme := regexp.MustCompile(`(?s)<form method="post"([^>]*)>(?:[^<]|<input[^>]*>)*<input type="hidden" name="action" value="modifier">`).FindStringSubmatch(corps)
	if forme == nil {
		t.Fatal("formulaire « Modifier » absent de /backups")
	}
	m := regexp.MustCompile(`action="([^"]+)"`).FindStringSubmatch(forme[1])
	if m == nil {
		t.Fatalf("formulaire sans adresse : %s", forme[0])
	}
	var id int64
	if err := b.c.db.QueryRow(`SELECT id FROM taches`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	b.post(c, m[1], url.Values{"csrf": {b.csrf(c, "/backups")}, "action": {"modifier"}, "id": {strconv.FormatInt(id, 10)}, "source": {"systemd"},
		"retour": {"/backups"}, "nom": {"restic"}, "periode": {"604800"}, "marge": {"2"}, "gravite": {"critical"}, "libelle": {"Restic du NAS"}, "sauvegarde": {"1"}})
	x := b.c.tacheParID(context.Background(), id)
	if x == nil || x.Libelle != "Restic du NAS" || x.Gravite != "critical" {
		_, corps, _ = b.get(c, "/backups")
		t.Errorf("tâche non modifiée : %+v\n%s", x, extraitMessage(corps))
	}
	_, corps, _ = b.get(c, "/backups")
	if !strings.Contains(corps, "Tâche modifiée") {
		t.Errorf("message de retour absent : %s", extraitMessage(corps))
	}
}

// extraitMessage : le message affiché en haut de la page.
func extraitMessage(corps string) string {
	return regexp.MustCompile(`(?s)<p class="message (?:ok|erreur)".*?</p>`).FindString(corps)
}

// Toute règle du groupe « taches » est comptée dans les rapports, ou écrite
// ici avec sa raison : une nouvelle règle ne peut plus être oubliée.
func TestReglesTachesToutesComptees(t *testing.T) {
	exclues := map[string]string{
		"DepotSauvegardePlein": "de la place à prévoir, pas une sauvegarde en échec",
		"VMSansSauvegarde":     "rien de prévu pour cette VM : ni un échec ni un retard",
	}
	connues := map[string]bool{}
	for _, r := range append(alertes.ReglesMirador(), modeles.Regles()...) {
		connues[r.Nom] = true
		if r.Groupe != "taches" && !strings.HasPrefix(r.Nom, "Sauvegarde") {
			continue
		}
		if reglesTaches[r.Nom] == (exclues[r.Nom] != "") {
			t.Errorf("%s : à compter dans reglesTaches, ou à écrire dans les exceptions avec sa raison", r.Nom)
		}
	}
	for n := range exclues {
		if !connues[n] {
			t.Errorf("exception %s : règle inconnue", n)
		}
	}
}

func TestNomProche(t *testing.T) {
	connus := []string{"AgentMuet", "EquipementMuet", "SondeEnEchec"}
	for n, veut := range map[string]string{"AgentMuets": "AgentMuet", "agentmuet": "AgentMuet", "AgenMuet": "AgentMuet", "ÉquipementMuet": "EquipementMuet",
		"Bonjour": "", strings.Repeat("a", 5000): ""} {
		if p := nomProche(n, connus); p != veut {
			t.Errorf("%.20q : %q, attendu %q", n, p, veut)
		}
	}
}

// Règles « machine en panne » : nom mal tapé refusé avec une proposition ;
// règle supprimée mais déjà enregistrée acceptée, et montrée sur la page.
func TestReglesPanneNomInconnu(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	c, _ := b.premierAdmin("admin", mdpAdmin)
	lire := func() []string {
		r, err := notif.LireReglages(ctx, b.c.db)
		if err != nil {
			t.Fatal(err)
		}
		return r.ReglesPanne
	}
	envoyer := func(panne, courant string) (string, string) {
		_, _, h := b.post(c, "/settings/notifications", url.Values{"csrf": {b.csrf(c, "/mute")}, "action": {"regles_panne"}, "regles_panne": {panne}, "regles_courant": {courant}})
		vers := h.Get("Location")
		_, corps, _ := b.get(c, "/mute")
		return vers, corps
	}
	avant := strings.Join(lire(), " ")
	vers, corps := envoyer("AgentMuet AgentMuets", "aucune")
	if !strings.HasPrefix(vers, "/mute") || !strings.Contains(corps, "Vouliez-vous dire « AgentMuet » ?") {
		t.Errorf("nom faux : retour %q, %s", vers, extraitMessage(corps))
	}
	if x := strings.Join(lire(), " "); x != avant {
		t.Errorf("enregistré malgré le refus : %s", x)
	}
	if _, corps = envoyer("AgentMuet", "PasUneRegleDuTout"); !strings.Contains(corps, "Les noms sont dans Alertes › Règles.") {
		t.Errorf("règle d'onduleur fausse : %s", extraitMessage(corps))
	}
	if _, corps = envoyer("AgentMuet", "aucune"); strings.Join(lire(), " ") != "AgentMuet" {
		t.Errorf("« aucune » refusée : %v %s", lire(), extraitMessage(corps))
	}
	// Ancienne règle supprimée depuis, encore enregistrée.
	r, _ := notif.LireReglages(ctx, b.c.db)
	r.ReglesPanne = []string{"AgentMuet", "RegleSupprimee"}
	if err := notif.EcrireReglages(ctx, b.c.db, r, b.c.opt.Cle, "essai", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	if _, corps = envoyer("AgentMuet RegleSupprimee", "aucune"); strings.Contains(corps, "Règle inconnue") {
		t.Errorf("règle déjà enregistrée refusée : %s", extraitMessage(corps))
	}
	if !strings.Contains(corps, "Aucune règle à ce nom, donc sans effet") || !strings.Contains(corps, "<code>RegleSupprimee</code>") {
		t.Error("règle supprimée pas montrée sur la page")
	}
}

// Aucun secret n'est gardé par le navigateur (37-refused-form.js) : chaque
// champ lu par f.secret est un mot de passe ou marqué data-secret.
func TestChampsSecretsJamaisGardes(t *testing.T) {
	tout := ""
	for _, s := range gabaritsPages(t) {
		tout += s
	}
	n := 0
	for _, m := range regexp.MustCompile(`\.secret\("([a-z0-9_]+)"\)`).FindAllStringSubmatch(sourcesConsole(t), -1) {
		n += strings.Count(tout, `{{template "secret" "`+m[1]+`"}}`)
		for _, champ := range regexp.MustCompile(`<(?:input|textarea)[^>]*\bname="`+m[1]+`"[^>]*`).FindAllString(tout, -1) {
			n++
			if !strings.Contains(champ, `type="password"`) && !strings.Contains(champ, "data-secret") {
				t.Errorf("%s : ni type=\"password\" ni data-secret", champ)
			}
		}
	}
	if n < 9 {
		t.Errorf("%d champ(s) secret(s) vus : le test ne regarde plus rien", n)
	}
	js, err := fs.ReadFile(fichiers, dossierPartiesJS+"/37-refused-form.js")
	if err != nil {
		t.Fatal(err)
	}
	// Seulement l'onglet, et seulement après un refus.
	if s := string(js); strings.Contains(s, "localStorage") || strings.Contains(s, `|password`) || !strings.Contains(s, "sessionStorage.removeItem(CLE)") {
		t.Error("37-refused-form.js : saisie gardée trop longtemps, ou mot de passe permis")
	}
}

// sourcesConsole : le code Go du paquet, sans les tests.
func sourcesConsole(t *testing.T) string {
	t.Helper()
	noms, _ := filepath.Glob("*.go")
	var s strings.Builder
	for _, n := range noms {
		if strings.HasSuffix(n, "_test.go") {
			continue
		}
		b, err := os.ReadFile(n)
		if err != nil {
			t.Fatal(err)
		}
		s.Write(b)
	}
	return s.String()
}

// Les messages de refus nomment le champ comme à l'écran, dans les deux langues.
func TestChampEnClair(t *testing.T) {
	for _, x := range [][2]string{
		{"max_brut_go : nombre de Go (0 = sans plafond)", "Métriques brutes, plafond : nombre de Go (0 = sans plafond)"},
		{"libre_jours : nombre entier attendu", "Adresse libre si pas vue depuis : nombre entier attendu"},
		{"sftp.hote : nom:port attendu", "SFTP, hôte:port : nom:port attendu"},
		{"rappel_critical : durée illisible (ex. 30s, 5m, 2h)", "Rappel, critique : durée illisible (ex. 30s, 5m, 2h)"},
		{"nom \"x\" invalide", "nom \"x\" invalide"},
		{"nas : machine inconnue", "nas : machine inconnue"},
		{"", ""},
	} {
		if s := champEnClair(i18n.FR, x[0]); s != x[1] {
			t.Errorf("%q : %q, attendu %q", x[0], s, x[1])
		}
	}
	if s := champEnClair(i18n.EN, i18n.Message(i18n.EN, "libre_jours : nombre entier attendu")); !strings.HasPrefix(s, "Address free if not seen for: ") {
		t.Errorf("en anglais : %q", s)
	}
	// Tout champ lu comme nombre ou durée a un nom d'écran.
	n := 0
	for _, m := range regexp.MustCompile(`\bf\.(?:entier|duree|mio|gio)\("([a-z0-9_]+)"`).FindAllStringSubmatch(sourcesConsole(t), -1) {
		n++
		k := m[1]
		if strings.HasSuffix(k, "_") {
			k += "critical" // « attente_ » + gravité
		}
		if titreDuChamp(i18n.FR, k) == "" {
			t.Errorf("%s : à ajouter dans titresChamps", k)
		}
	}
	if n < 20 {
		t.Errorf("%d champs vus : le test ne regarde plus rien", n)
	}
	for k, v := range titresChamps {
		if i18n.T(i18n.EN, v) == v && v != "S3, secret" {
			t.Errorf("%s : « %s » non traduit", k, v)
		}
	}
}

// Application : la cause est l'élément qui explique l'état.
func TestCauseApplication(t *testing.T) {
	sonde := func(nom, texte, classe string, cle bool) servicesmetier.EtatComposant {
		return servicesmetier.EtatComposant{Composant: servicesmetier.Composant{Sorte: servicesmetier.Sonde, Nom: nom, Cle: cle}, Texte: texte, Classe: classe}
	}
	for _, x := range []struct {
		e    []servicesmetier.EtatComposant
		veut string
	}{
		{[]servicesmetier.EtatComposant{sonde("web", "Lente · 2 s", "attention", false), sonde("site", "Pas d'essai", "", true)}, "site"},
		{[]servicesmetier.EtatComposant{sonde("site", "Pas d'essai", "", true), sonde("dns", "Échec", "erreur", true)}, "dns"},
		{[]servicesmetier.EtatComposant{sonde("web", "Échec", "erreur", false), sonde("site", "Lente · 2 s", "attention", true)}, "site"},
		{[]servicesmetier.EtatComposant{sonde("web", "Pas d'essai", "", false), sonde("site", "OK · 9 ms", "ok", true)}, ""},
	} {
		s := causeApp(i18n.FR, servicesmetier.EtatService{Etat: servicesmetier.Panne, Service: servicesmetier.Service{Nom: "essai"}, Composants: x.e})
		if x.veut == "" && s != "" || !strings.Contains(s, x.veut) {
			t.Errorf("cause %q, attendu %q", s, x.veut)
		}
	}
}

// À l'écran : une application dont la sonde clé attend son premier essai est
// « État inconnu », avec la bonne cause, et n'est pas annoncée en panne.
func TestPageApplicationSansEssai(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	b.metriquesSimulees(t, nil)
	poserSondes(t, b, essais.Sonde{Nom: "site", Type: essais.HTTP, Cible: "https://www.example.org", Depuis: essais.ServeurLocal})
	if err := servicesmetier.Enregistrer(ctx, b.c.db, []servicesmetier.Service{{Nom: "Boutique", Composants: []servicesmetier.Composant{{Sorte: servicesmetier.Sonde, Nom: "site", Cle: true}}}}, "essai", "", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	c, _ := b.premierAdmin("admin", mdpAdmin)
	for _, chemin := range []string{"/applications", "/applications/Boutique"} {
		_, corps, _ := b.get(c, chemin)
		pageContient(t, corps, []string{"État inconnu", "Sonde site : Pas d"}, []string{"est en panne", "bandeau-accueil erreur", "carte app panne"})
	}
}
