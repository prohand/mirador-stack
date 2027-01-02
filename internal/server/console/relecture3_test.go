// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"encoding/json"
	"html"
	"html/template"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/auth"
	"mirador-stack/internal/server/crowdsec/fausselapi"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/ipam"
)

// Seconde relecture du 02/01, pages et formulaires (SPEC § 615).

// Entrée après un nouveau mot de passe active « Changer le rôle » : le mot de
// passe est changé, et la page le dit.
func TestMotDePasseAvecEntree(t *testing.T) {
	b := nouveauBanc(t)
	c, secret := b.premierAdmin("admin", mdpAdmin)
	if err := auth.CreerUtilisateur(t.Context(), b.db, "lea", auth.RoleLecture, "mot de passe de lea", "test", "", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	empreinte := func() string {
		u, _ := auth.LireUtilisateur(t.Context(), b.db, "lea")
		return u.Role + " " + u.MotDePasse
	}
	essai := func(role, mdp string) string {
		t.Helper()
		b.h.avancer(31 * time.Second)
		_, _, h := b.post(c, "/users", url.Values{"csrf": {b.csrf(c, "/users")}, "action": {"role"}, "nom": {"lea"}, "role": {role}, "mot_de_passe": {mdp}, "code": {b.code(secret)}})
		_, corps, _ := b.get(c, h.Get("Location"))
		return html.UnescapeString(corps)
	}
	avant := empreinte()
	pageContient(t, essai("admin", "un nouveau mot de passe"), []string{"changer l'un, puis l'autre"}, nil)
	pageContient(t, essai("lecture", ""), []string{"rien n'a été changé"}, nil)
	if empreinte() != avant {
		t.Error("compte changé par une demande refusée")
	}
	pageContient(t, essai("lecture", "un nouveau mot de passe"), []string{"ot de passe changé"}, nil)
	if x := empreinte(); x == avant || !strings.HasPrefix(x, "lecture ") {
		t.Error("mot de passe pas changé")
	}
	pageContient(t, essai("admin", ""), []string{"ôle du compte changé"}, nil)
}

// Les liens et les formulaires des listes gardent les autres filtres ; une
// recherche sans résultat ne dit pas « tout va bien ».
func TestFiltresGardes(t *testing.T) {
	b := nouveauBanc(t)
	b.h.avancer(time.Since(b.h.maintenant()))
	c, _ := b.premierAdmin("admin", mdpAdmin)
	b.machinesApprouvees(t, "web1", "nas", "pve")
	b.executer(t, `UPDATE machines SET site = 'Paris' WHERE nom IN ('web1', 'nas')`)
	b.executer(t, `UPDATE machines SET site = 'Lyon' WHERE nom = 'pve'`)
	b.executer(t, `UPDATE machines SET version_agent = '0.1.0'`)
	page := func(chemin string) string {
		t.Helper()
		code, corps, _ := b.get(c, chemin)
		if code != http.StatusOK {
			t.Fatal(chemin, code)
		}
		return html.UnescapeString(corps)
	}
	nav := regexp.MustCompile(`(?s)<nav class="filtres-maj".*?</nav>`).FindString(page("/updates?site=Paris"))
	pageContient(t, nav, []string{`"/updates?site=Paris#machines"`, `etat=retard&site=Paris#machines`, "<b>2</b>"}, []string{"<b>3</b>"})
	pageContient(t, page("/updates?site=Inconnu"), []string{`"/updates#machines"`, "<b>3</b>"}, nil)
	pageContient(t, page("/items?q=web"), []string{`href="/items?q=web"`, `href="/items?sorte=machine&q=web"`}, nil)
	pageContient(t, page("/machines?q=web&site=Paris&vue=liste"), []string{`<a href="/machines?vue=liste&site=Paris">Effacer</a>`}, nil)
	pageContient(t, page("/tasks?filtre=probleme&q=zzz"), []string{"Aucune tâche ne correspond à la recherche."}, []string{`class="vide ok"`})
	pageContient(t, page("/backups?filtre=probleme&q=zzz"), []string{"Aucune sauvegarde ne correspond à la recherche."}, []string{`class="vide ok"`})
	pageContient(t, page("/alerts?regle=machine_muette&jours=7"), []string{`name="jours" value="7"`, `<option value="critical">critique</option>`}, nil)
	pageContient(t, page("/logs?vue=groupes&tri=erreurs&periode=1h"), []string{`name="vue" value="groupes"`, `name="tri" value="erreurs"`}, nil)
	pageContient(t, page("/account"), []string{"rôle <strong>Admin</strong>"}, nil)

	// Recherche enregistrée : son formulaire de suppression est là aussi dans
	// « Voir autour ».
	b.post(c, "/logs/searches", url.Values{"csrf": {b.csrf(c, "/logs")}, "action": {"ajouter"}, "nom": {"SSH"}, "requete": {"q=sshd&periode=1h"}})
	autour := page("/logs?host=web1&autour=" + strconv.FormatInt(b.h.maintenant().UnixMilli(), 10))
	if strings.Contains(autour, `form="suppr-`) && !strings.Contains(autour, `id="suppr-`) {
		t.Error("« Voir autour » : bouton de suppression sans formulaire")
	}

	// Statut traduit sur la fiche.
	b.executer(t, `UPDATE machines SET statut = 'en_attente' WHERE nom = 'pve'`)
	pageContient(t, page("/machines/pve"), []string{`attention">en attente</span>`}, []string{"en_attente"})
}

// « Débannir » ramène à la liste avec ses filtres.
func TestDebannirGardeLesFiltres(t *testing.T) {
	b := nouveauBanc(t)
	b.h.avancer(time.Since(b.h.maintenant()))
	c, _ := b.premierAdmin("admin", mdpAdmin)
	s, faux, adresse := b.crowdsecEssai(t)
	t0 := b.h.maintenant()
	faux.Ajouter(fausselapi.Alerte{T: t0.Add(-time.Hour), Scenario: "crowdsecurity/ssh-bf", Machine: "vps", Valeur: "203.0.113.66", N: 6, Decisions: []fausselapi.Decision{{Fin: t0.Add(3 * time.Hour)}}})
	v := url.Values{"csrf": {b.csrf(c, cheminCrowdsec)}, "action": {"enregistrer"}, "adresse": {adresse}, "compte": {fausselapi.Compte}, "mdp": {fausselapi.MotDePasse}}
	b.post(c, cheminCrowdsec, v)
	if err := s.Tour(t.Context(), t0); err != nil {
		t.Fatal(err)
	}
	_, corps, _ := b.get(c, cheminCrowdsec+"?vue=bannissements&q=203.0.113")
	m := regexp.MustCompile(`name="action" value="debannir"><input type="hidden" name="retour" value="([^"]*)"`).FindStringSubmatch(corps)
	if m == nil || !strings.Contains(m[1], "vue=bannissements") || !strings.Contains(m[1], "q=203.0.113") {
		t.Errorf("retour après « Débannir » : %v", m)
	}
}

// L'essai du masquage rend le formulaire tel qu'envoyé.
func TestEssaiMasquageGardeLaSaisie(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(c, "/settings/agents")
	coches := regexp.MustCompile(`name="modeles" value="([^"]+)" checked`).FindAllStringSubmatch(corps, -1)
	if len(coches) < 2 {
		t.Fatal("modèles de masquage introuvables")
	}
	_, corps, _ = b.post(c, "/settings/agents/masking", url.Values{"csrf": {b.csrf(c, "/settings/agents")}, "modeles": {coches[0][1]}, "perso": {"badge=\\d+"}, "ligne": {"badge=42"}})
	pageContient(t, corps, []string{`value="` + coches[0][1] + `" checked`, `badge=\d&#43;</textarea>`}, []string{`value="` + coches[1][1] + `" checked`})
}

// Sonde faite depuis un collecteur qui n'est plus approuvé : modifier son nom
// ne la déplace pas sur le serveur sans le dire.
func TestSondeDUnCollecteurAbsent(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	b.executer(t, `INSERT INTO machines(nom, statut, type, cree_le) VALUES ('collecteur-lan', 'approuvee', 'collecteur', 1)`)
	b.post(c, "/probes", url.Values{"csrf": {b.csrf(c, "/probes")}, "action": {"ajouter"}, "type": {"tcp"}, "nom": {"nas"}, "cible": {"192.168.1.10:22"}, "depuis": {"collecteur-lan"}})
	b.executer(t, `UPDATE machines SET statut = 'refusee'`)
	_, corps, _ := b.get(c, "/probes/nas")
	pageContient(t, html.UnescapeString(corps), []string{`<option value="collecteur-lan" selected>`}, nil)
}

// Intervalle du contrôleur UniFi : montré dans le formulaire, donc pas remis à
// 60 s quand on change autre chose.
func TestUniFiIntervalleGarde(t *testing.T) {
	b := nouveauBanc(t)
	c, secret := b.premierAdmin("admin", mdpAdmin)
	b.executer(t, `INSERT INTO machines(nom, statut, type, cree_le) VALUES ('collecteur-lan', 'approuvee', 'collecteur', 1), ('unifi', 'approuvee', 'agent', 1)`)
	idC, _ := flotte.IDMachine(t.Context(), b.db, "collecteur-lan")
	idU, _ := flotte.IDMachine(t.Context(), b.db, "unifi")
	_ = flotte.RattacherEquipement(t.Context(), b.db, idC, idU, "admin", b.h.maintenant())
	b.h.avancer(31 * time.Second)
	b.post(c, "/machines/collecteur-lan", url.Values{"csrf": {b.csrf(c, "/machines")}, "action": {"unifi"}, "machine": {"unifi"}, "adresse": {"https://192.168.1.5"}, "mode": {"compte"},
		"utilisateur": {"lecture"}, "secret": {"mot-de-passe-unifi"}, "empreinte": {strings.Repeat("ab", 32)}, "intervalle": {"2m"}, "code": {b.code(secret)}})
	_, corps, _ := b.get(c, "/machines/collecteur-lan")
	pageContient(t, corps, []string{`name="intervalle" size="5" placeholder="60s" value="2m0s"`}, nil)
}

// IPAM illisible : le schéma réseau le dit ; « désactivé » serait faux, et
// n'est pas gardé en mémoire.
func TestSchemaIpamIllisible(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	b.executer(t, `INSERT INTO reglages(cle, valeur, modifie_le) VALUES (?1, '{"actif":', 1) ON CONFLICT(cle) DO UPDATE SET valeur = '{"actif":'`, ipam.Cle)
	b.c.ipamCourant.Store(0)
	_, corps, _ := b.get(c, "/network-map?vue=logique")
	pageContient(t, html.UnescapeString(corps), []string{"n'ont pas pu être lues"}, []string{"désactivé pour l'instant"})
	r := ipam.Defaut()
	r.Actif = true
	brut, _ := json.Marshal(r)
	b.executer(t, `UPDATE reglages SET valeur = ? WHERE cle = ?`, string(brut), ipam.Cle)
	_, corps, _ = b.get(c, "/network-map?vue=logique")
	pageContient(t, html.UnescapeString(corps), nil, []string{"n'ont pas pu être lues", "désactivé pour l'instant"})
}

// Valeurs abrégées : virgule en français, point en anglais ; la fiche d'une
// alerte et celle d'une règle passent par ces fonctions.
func TestValeurCourteAnglais(t *testing.T) {
	for l, attendu := range map[i18n.Langue]string{i18n.FR: "12,3 k 12,3 k", i18n.EN: "12.3 k 12.3 k"} {
		var b strings.Builder
		if err := template.Must(template.New("").Funcs(fonctions(l)).Parse(`{{valeurCourte 12345.0}} {{valeur "12,3 k"}}`)).Execute(&b, nil); err != nil || b.String() != attendu {
			t.Errorf("%s : %q %v", l, b.String(), err)
		}
	}
	p := gabaritsPages(t)
	if !strings.Contains(p["gabarits/pages/alerte.html"], "{{valeur .Valeur}}") || !strings.Contains(p["gabarits/pages/regle.html"], "{{valeurCourte .ValeurMax}}") {
		t.Error("valeur écrite sans passer par la langue")
	}
}
