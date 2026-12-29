// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/flotte"
)

// Noms d'hôte trop communs (pastille « nom à changer ? »).
func TestNomBanal(t *testing.T) {
	for _, n := range []string{"debian", "Ubuntu", "localhost", "raspberrypi", "pve", "vps-1a2b3c4d", "ip-10-0-0-5", "ubuntu-s-1vcpu-1gb-fra1-01"} {
		if !nomBanal(n) {
			t.Errorf("%q devrait être banal", n)
		}
	}
	for _, n := range []string{"srv-web", "nas", "pve-maison", "rpi-garage", "debianne"} {
		if nomBanal(n) {
			t.Errorf("%q ne devrait pas être banal", n)
		}
	}
}

// Réseau d'une demande comparé à ceux des machines approuvées (pastille
// « adresse inconnue »).
func TestAdresseInconnue(t *testing.T) {
	connus := reseauxConnus([]vueMachine{
		{InfoMachine: flotte.InfoMachine{DerniereIP: "198.51.100.4"}},
		{InfoMachine: flotte.InfoMachine{IPEnrolement: "2001:db8:1:2::10"}},
	})
	cas := map[string]bool{
		"198.51.100.4":        false, // même adresse
		"198.51.100.200":      false, // même /24
		"198.51.100.9:51234":  false, // avec port
		"::ffff:198.51.100.7": false, // IPv4 écrite en IPv6
		"2001:db8:1:2::99":    false, // même /64
		"203.0.113.50":        true,
		"2001:db8:1:3::1":     true,
		"":                    false, // illisible : rien à signaler
		"pas une adresse":     false,
	}
	for ip, attendu := range cas {
		if got := adresseInconnue(ip, connus); got != attendu {
			t.Errorf("%q : %v, attendu %v", ip, got, attendu)
		}
	}
	// Aucune machine connue (la première) : jamais de pastille.
	if adresseInconnue("203.0.113.50", reseauxConnus(nil)) {
		t.Error("pastille sans aucune machine approuvée")
	}
}

// Valeurs de l'adresse ramenées aux choix admis, liens courts.
func TestFiltresMachines(t *testing.T) {
	f := lireFiltresMachines("<script>", "tout", " web ")
	if f.Vue != "site" || f.Filtre != "" || f.Q != "web" {
		t.Fatalf("valeurs non ramenées aux choix admis : %+v", f)
	}
	if l := lireFiltresMachines("", "", "").Lien("vue", "site"); l != "/machines" {
		t.Errorf("lien par défaut : %q", l)
	}
	if l := f.Lien("filtre", "problemes"); l != "/machines?filtre=problemes&q=web" {
		t.Errorf("lien : %q", l)
	}
	if l := lireFiltresMachines("groupe", "", "a&b").Lien("", ""); l != "/machines?vue=groupe&q=a%26b" {
		t.Errorf("recherche non échappée : %q", l)
	}
	if f := lireFiltresMachines("", "", strings.Repeat("x", 500)); len(f.Q) != 100 {
		t.Errorf("recherche non bornée : %d", len(f.Q))
	}
}

func vm(nom, site, groupe string, muette bool, echec, releve, typ string) vueMachine {
	return vueMachine{InfoMachine: flotte.InfoMachine{Nom: nom, Site: site, Groupe: groupe, MajEchec: echec, Type: typ},
		Muette: muette, ReleveePar: releve}
}

// Blocs par site : problèmes en premier, équipement sous son collecteur,
// bloc « sans site » en dernier ; filtres et compteurs.
func TestRegrouperMachines(t *testing.T) {
	ms := []vueMachine{
		vm("srv-web", "ovh", "web", false, "", "", "agent"),
		vm("collecteur-lan", "maison", "", false, "", "", "collecteur"),
		vm("synology", "maison", "stockage", true, "", "collecteur-lan", "agent"),
		vm("nas", "maison", "stockage", false, "", "", "agent"),
		vm("pve", "maison", "proxmox", false, "signature refusée", "", "agent"),
		vm("rpi", "", "", false, "", "", "agent"),
	}
	g := regrouperMachines(ms, lireFiltresMachines("", "", ""))
	var titres []string
	for _, x := range g {
		titres = append(titres, x.Titre)
	}
	if strings.Join(titres, ",") != "maison,ovh," {
		t.Fatalf("blocs : %q", titres)
	}
	var noms []string
	for _, m := range g[0].Machines {
		noms = append(noms, m.Nom)
	}
	// collecteur-lan remonte avec son équipement muet, placé juste dessous.
	if strings.Join(noms, ",") != "collecteur-lan,synology,pve,nas" || !g[0].Machines[1].Sous {
		t.Fatalf("ordre du bloc maison : %v", noms)
	}
	if g[0].Problemes != 2 || g[1].Problemes != 0 {
		t.Errorf("problèmes : %d, %d", g[0].Problemes, g[1].Problemes)
	}
	// Filtre « problèmes » : synology seul dans son bloc (collecteur absent : pas « sous »).
	g = regrouperMachines(ms, lireFiltresMachines("liste", "problemes", ""))
	if len(g) != 1 || len(g[0].Machines) != 2 || g[0].Machines[0].Sous || g[0].Machines[1].Sous {
		t.Fatalf("filtre problèmes : %+v", g)
	}
	// Recherche sur le groupe, et compteurs après recherche.
	f := lireFiltresMachines("groupe", "", "STOCK")
	if g = regrouperMachines(ms, f); len(g) != 1 || g[0].Titre != "stockage" || len(g[0].Machines) != 2 {
		t.Fatalf("recherche : %+v", g)
	}
	if c := f.compter(ms); c != (compteursFiltres{Toutes: 2, Problemes: 1, Agents: 1, Collecteurs: 1}) {
		t.Errorf("compteurs : %+v", c)
	}
}

// Page Machines de bout en bout : machines en attente avec leurs
// pastilles, filtres dans l'adresse, liste des en attente bornée.
func TestPageMachines(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	maintenant := b.h.maintenant().Unix()
	if _, err := b.c.db.Exec(`INSERT INTO machines(nom, statut, type, site, groupe, cree_le, vu_le, derniere_ip, maj_echec) VALUES
		('srv-web', 'approuvee', 'agent', 'ovh', 'web', 1, ?, '203.0.113.10', ''),
		('pve-maison', 'approuvee', 'agent', 'maison', 'proxmox', 1, ?, '198.51.100.4', 'signature refusée'),
		('ancien', 'refusee', 'agent', '', '', 1, 0, '', '')`, maintenant, maintenant); err != nil {
		t.Fatal(err)
	}
	if _, err := b.c.db.Exec(`INSERT INTO machines(nom, statut, cree_le, ip_enrolement) VALUES
		('debian', 'en_attente', ?, '192.0.2.77'), ('srv-mail', 'en_attente', ?, '203.0.113.51')`, maintenant-60, maintenant-30); err != nil {
		t.Fatal(err)
	}
	_, corps, _ := b.get(c, "/machines")
	for _, attendu := range []string{"2 machines demandent à entrer", "Nom à changer ?", "Adresse inconnue", `href="/machines/add"`,
		"Problèmes (1)", ">ovh<", ">maison<", "refusée", `form="ap-debian"`} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("absent de /machines : %q", attendu)
		}
	}
	// Une seule pastille de chaque : srv-mail a un nom choisi et vient d'un réseau connu.
	if strings.Count(corps, "Nom à changer ?") != 1 || strings.Count(corps, ">Adresse inconnue<") != 1 {
		t.Error("pastilles en trop")
	}
	// Plus ancienne demande d'abord.
	if strings.Index(corps, `form="ap-debian"`) > strings.Index(corps, `form="ap-srv-mail"`) {
		t.Error("ordre des machines en attente")
	}
	// Tuiles (SPEC § 120) : une par machine, cases d'état en haut ; le
	// tableau reste dans la page (bascule par le navigateur).
	for _, attendu := range []string{`<div class="tuile-machine point-erreur">`, `<a class="nom" href="/machines/pve-maison">pve-maison</a>`,
		`title="signature refusée">Mise à jour en échec</a>`, `class="cases-etat cases-trois"`, `toutes répondent`, `data-bascule-machines hidden`, `<div class="vue-tableau">`} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("tuiles : %q absent", attendu)
		}
	}
	// SPEC § 265 : plus de case « Muettes » (dans « En ligne ») ; colonne
	// « Adresse utilisée » absente quand aucune machine n'en a.
	if strings.Contains(corps, "<small>Muettes</small>") || strings.Contains(corps, ">Adresse utilisée<") {
		t.Error("case « Muettes » ou colonne vide « Adresse utilisée » en trop")
	}
	// Retour du 22/11 : un équipement relevé par un collecteur a sa tuile
	// (pas seulement une puce dans celle du collecteur).
	tuiles := tuilesDe([]vueMachine{{InfoMachine: flotte.InfoMachine{Nom: "collecteur-lan", Type: "collecteur", VuLe: 1}},
		{InfoMachine: flotte.InfoMachine{Nom: "nas", Env: "nas", VuLe: 1}, ReleveePar: "collecteur-lan", Sous: true}}, nil)
	// Équipement qui va bien : compté, sans pastille (la tuile du collecteur
	// ne grandit pas avec le parc).
	if len(tuiles) != 2 || tuiles[1].Nom != "nas" || tuiles[1].Icone != "stockage" || tuiles[0].NbEquipements != 1 || len(tuiles[0].Equipements) != 0 {
		t.Errorf("tuiles d'un collecteur et de son équipement : %+v", tuiles)
	}
	// 6 équipements muets : 4 pastilles et « +2 ».
	ms := []vueMachine{{InfoMachine: flotte.InfoMachine{Nom: "col", Type: "collecteur", VuLe: 1}}}
	for i := 0; i < 6; i++ {
		ms = append(ms, vueMachine{InfoMachine: flotte.InfoMachine{Nom: "eq" + itoa(int64(i))}, ReleveePar: "col", Sous: true, Muette: true})
	}
	if tu := tuilesDe(ms, nil); len(tu) != 7 || tu[0].NbEquipements != 6 || len(tu[0].Equipements) != 4 || tu[0].Autres != 2 {
		t.Errorf("collecteur avec 6 équipements muets : %d tuiles, %d pastilles, +%d", len(tu), len(tu[0].Equipements), tu[0].Autres)
	}
	_, corps, _ = b.get(c, "/machines?filtre=problemes")
	if strings.Contains(corps, `href="/machines/srv-web"`) || !strings.Contains(corps, `href="/machines/pve-maison"`) {
		t.Error("filtre « problèmes »")
	}
	_, corps, _ = b.get(c, "/machines?q="+url.QueryEscape("aucune-machine"))
	if !strings.Contains(corps, "Aucune machine ne correspond") {
		t.Error("recherche sans résultat")
	}
	// Plus de 5 en attente : les autres derrière un lien.
	for i := 0; i < 5; i++ {
		if _, err := b.c.db.Exec(`INSERT INTO machines(nom, statut, cree_le) VALUES (?, 'en_attente', ?)`, "m"+itoa(int64(i)), maintenant); err != nil {
			t.Fatal(err)
		}
	}
	_, corps, _ = b.get(c, "/machines")
	if !strings.Contains(corps, "7 machines demandent à entrer") || !strings.Contains(corps, "Voir les 2 autres") || strings.Count(corps, `form="ap-`) != 5*5 {
		t.Errorf("liste bornée : %d champs", strings.Count(corps, `form="ap-`))
	}
	if _, corps, _ = b.get(c, "/machines?attente=toutes"); strings.Count(corps, `form="ap-`) != 7*5 {
		t.Error("« voir tout » ne montre pas tout")
	}
}

// Page d'ajout : étapes, jeton créé puis commande affichée sur la même page.
func TestPageAjouter(t *testing.T) {
	b := nouveauBanc(t)
	c, secret := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(c, "/machines/add?quoi=n-importe-quoi")
	if !strings.Contains(corps, "2. Réglages de la machine<") || strings.Contains(corps, "MIRADOR_JETON") {
		t.Fatal("page d'ajout par défaut")
	}
	if _, corps, _ = b.get(c, "/machines/add?quoi=collecteur"); !strings.Contains(corps, `name="type_machine" value="collecteur"`) {
		t.Fatal("choix collecteur")
	}
	csrf := b.csrf(c, "/machines/add")
	b.h.avancer(31 * time.Second)
	_, corps, _ = b.post(c, "/machines/token", url.Values{"csrf": {csrf}, "nom": {"srv-web"}, "duree": {"1h"}, "code": {b.code(secret)}})
	if !strings.Contains(corps, "Commande à coller") || !strings.Contains(corps, "mirador-agent-install.sh --serveur https://ADRESSE-INGESTION --nom srv-web") ||
		!strings.Contains(corps, `data-copier="#commande-ajout"`) {
		t.Fatal("commande absente après création du jeton")
	}
	// Même jeton pour Windows (PowerShell), mêmes choix.
	if !strings.Contains(corps, `mirador-agent-install.ps1 -Serveur https://ADRESSE-INGESTION -Nom srv-web`) ||
		!strings.Contains(corps, "/api/agent/v1/install/windows") || !strings.Contains(corps, `data-copier="#commande-windows"`) {
		t.Fatal("commande Windows absente")
	}
	// FreeBSD (SPEC § 175) : même jeton, mêmes choix, « env » pour csh.
	if !strings.Contains(corps, "env MIRADOR_JETON=mirador_enrol_") ||
		!strings.Contains(corps, "mirador-agent-install-freebsd.sh --serveur https://ADRESSE-INGESTION --nom srv-web</pre>") ||
		!strings.Contains(corps, "/api/agent/v1/install/freebsd") || !strings.Contains(corps, `data-copier="#commande-freebsd"`) {
		t.Fatal("commande FreeBSD absente")
	}
	// Paquet MSI (SPEC § 170), mêmes choix.
	if !strings.Contains(corps, "/qn SERVEUR=https://ADRESSE-INGESTION JETON=mirador_enrol_") || !strings.Contains(corps, " NOM=srv-web</pre>") ||
		!strings.Contains(corps, "MIRADOR_NOM=srv-web</pre>") {
		t.Fatal("commande MSI absente")
	}
	// Jeton de déploiement : pas de nom imposé, puis 50 machines.
	b.h.avancer(31 * time.Second)
	_, corps, _ = b.post(c, "/machines/token", url.Values{"csrf": {csrf}, "nom": {"srv-x"}, "machines": {"50"}, "duree": {"720h"}, "code": {b.code(secret)}})
	if strings.Contains(corps, "MIRADOR_JETON=") {
		t.Fatal("jeton de déploiement avec un nom imposé")
	}
	b.h.avancer(31 * time.Second)
	_, corps, _ = b.post(c, "/machines/token", url.Values{"csrf": {csrf}, "machines": {"50"}, "duree": {"720h"}, "envoi": {"metriques"}, "code": {b.code(secret)}})
	if !strings.Contains(corps, "50 machines au plus") || !strings.Contains(corps, "JETON=mirador_enrol_") ||
		!strings.Contains(corps, "MIRADOR_JOURNAL=non</pre>") || !strings.Contains(corps, "<details open>") {
		t.Fatal("jeton de déploiement : page incomplète")
	}
	// Proxy sortant (SPEC § 174) : dans les cinq commandes, téléchargement
	// compris ; une forme douteuse est refusée AVANT de créer le jeton.
	b.h.avancer(31 * time.Second)
	_, corps, _ = b.post(c, "/machines/token", url.Values{"csrf": {csrf}, "duree": {"1h"}, "proxy": {"http://proxy.lan:3128"}, "code": {b.code(secret)}})
	for _, attendu := range []string{"curl -fsSL -x http://proxy.lan:3128 https://ADRESSE-INGESTION/api/agent/v1/install -o",
		"--proxy http://proxy.lan:3128</pre>", "-UseBasicParsing -Proxy http://proxy.lan:3128 https://", "-Proxy http://proxy.lan:3128</pre>", "-x http://proxy.lan:3128 https://ADRESSE-INGESTION/api/agent/v1/install/freebsd",
		" PROXY=http://proxy.lan:3128</pre>", "MIRADOR_PROXY=http://proxy.lan:3128</pre>"} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("proxy : %q absent", attendu)
		}
	}
	avant, _ := flotte.ListerJetonsActifs(context.Background(), b.c.db, b.h.t)
	for _, mauvais := range []string{"http://proxy.lan:3128;reboot", "http://u:p@proxy.lan:3128", "socks5://proxy.lan:1080", "proxy.lan"} {
		b.h.avancer(31 * time.Second)
		_, corps, _ = b.post(c, "/machines/token", url.Values{"csrf": {csrf}, "duree": {"1h"}, "proxy": {mauvais}, "code": {b.code(secret)}})
		if strings.Contains(corps, "MIRADOR_JETON=mirador_enrol_") {
			t.Errorf("proxy %q accepté", mauvais)
		}
	}
	if apres, _ := flotte.ListerJetonsActifs(context.Background(), b.c.db, b.h.t); len(apres) != len(avant) {
		t.Errorf("jetons créés malgré un proxy refusé : %d → %d", len(avant), len(apres))
	}
	// Message de retour traduit (vu sur la démo : « Jeton to déploiement »).
	if m := i18n.Message(i18n.EN, "jeton de déploiement créé : 300 machines au plus, il n'est affiché qu'ici"); m != "deployment token created: 300 machines at most, it is only shown here" {
		t.Errorf("message anglais : %q", m)
	}
	// MSI : administrateurs ; absent de cette image de test.
	if code, _, _ := b.get(c, "/machines/msi"); code != http.StatusNotFound {
		t.Fatalf("MSI absent : %d", code)
	}
	_ = os.WriteFile(flotte.CheminMSI(b.c.opt.DossierAgent), []byte("msi"), 0o600)
	if code, corps, h := b.get(c, "/machines/msi"); code != http.StatusOK || corps != "msi" || !strings.Contains(h.Get("Content-Disposition"), ".msi") {
		t.Fatalf("MSI : %d %q %q", code, corps, h)
	}
	// Nom réservé par l'interface : refusé.
	b.h.avancer(31 * time.Second)
	b.post(c, "/machines/device", url.Values{"csrf": {csrf}, "nom": {"ajouter"}, "code": {b.code(secret)}})
	if _, err := flotte.IDMachine(context.Background(), b.c.db, "ajouter"); err == nil {
		t.Error("équipement « ajouter » créé : sa page serait inaccessible")
	}
}

// Relecture du 21/11 : « site:x » cherche la valeur exacte du site (lien
// « +N » de Réglages › Sites), pas un mot dans le nom.
func TestRechercheExacteSite(t *testing.T) {
	f := lireFiltresMachines("", "", "site:maison")
	if !f.trouve(vm("nas", "maison", "", false, "", "", "agent")) {
		t.Error("machine du site non trouvée")
	}
	if f.trouve(vm("maison-pc", "ovh", "", false, "", "", "agent")) || f.trouve(vm("x", "maison2", "", false, "", "", "agent")) {
		t.Error("recherche exacte : nom ou site voisin compté")
	}
	if !lireFiltresMachines("", "", "groupe:web").trouve(vm("a", "", "web", false, "", "", "agent")) {
		t.Error("groupe:")
	}
}

// Case « Machines à mettre à jour » (retour du 25/11) : nombre de machines
// en grand, total des paquets dessous, filtre « paquets » derrière le lien.
func TestCasePaquets(t *testing.T) {
	ms := []vueMachine{{InfoMachine: flotte.InfoMachine{Nom: "a", VuLe: 1}}, {InfoMachine: flotte.InfoMachine{Nom: "b", VuLe: 1}},
		{InfoMachine: flotte.InfoMachine{Nom: "c", VuLe: 1}}}
	mesures := map[string]*ligneParc{"a": {Paquets: 68, PaquetsSecurite: 2}, "b": {Paquets: 5}}
	c := calculerCases(ms, mesures, 0)
	if c.MachinesPaquets != 2 || c.Paquets != 73 || c.DetailPaquets != "73 paquets en tout, dont 2 de sécurité (a)" {
		t.Errorf("case : %d machines, %d paquets, %q", c.MachinesPaquets, c.Paquets, c.DetailPaquets)
	}
	f := lireFiltresMachines("", "paquets", "")
	if f.Filtre != "paquets" || !f.garde(vueMachine{Paquets: 3}) || f.garde(vueMachine{}) {
		t.Error("filtre « paquets »")
	}
	// Retour du 10/12 (SPEC § 183.7) : le grand chiffre ne compte que les
	// machines à paquets de sécurité ; les autres en petit dessous.
	if c.MachinesSecurite != 1 || c.DetailSecuriteL("fr") != "a (2 paquets)" ||
		c.AutresMajL("fr") != "+ 1 machine avec des mises à jour normales" ||
		c.AutresMajL("en") != "+ 1 machine with regular updates" || c.DetailSecuriteL("en") != "a (2 packages)" {
		t.Errorf("case sécurité : %d, %q, %q, %q", c.MachinesSecurite, c.DetailSecuriteL("fr"), c.AutresMajL("fr"), c.AutresMajL("en"))
	}
	f = lireFiltresMachines("", "securite", "")
	if f.Filtre != "securite" || !f.garde(vueMachine{Paquets: 3, PaquetsSecurite: 1}) || f.garde(vueMachine{Paquets: 3}) {
		t.Error("filtre « securite »")
	}
	// Rien en sécurité : « aucune » est écrit par la page, le reste dessous.
	c = calculerCases(ms, map[string]*ligneParc{"a": {Paquets: 1}, "b": {Paquets: 1}, "c": {Paquets: 1}}, 0)
	if c.MachinesSecurite != 0 || c.DetailSecuriteL("fr") != "" || c.AutresMajL("fr") != "+ 3 machines avec des mises à jour normales" {
		t.Errorf("sans sécurité : %d, %q", c.MachinesSecurite, c.AutresMajL("fr"))
	}
	if c = calculerCases(ms, nil, 0); c.AutresMajL("fr") != "" {
		t.Error("tout à jour : mises à jour normales affichées")
	}
}

// Retour du 26/11 : « À regarder 1 » (sup, disque bientôt plein) mais
// « Problèmes (0) » : le filtre compte aussi les points orange.
func TestProblemeAvecPointOrange(t *testing.T) {
	v := vueMachine{InfoMachine: flotte.InfoMachine{Nom: "sup", VuLe: 1}}
	if v.Probleme() {
		t.Fatal("machine sans souci comptée")
	}
	v.PointAttention = pointMachine(v, &ligneParc{PleinDans: "plein dans 13 j"}) != "ok"
	if !v.Probleme() || !(filtresPage{Filtre: "problemes"}).garde(v) {
		t.Error("disque bientôt plein absent du filtre « Problèmes »")
	}
}

// Adresse utilisée (SPEC § 172) : colonne, pastille « autre adresse » et
// bandeau quand une machine appelle une autre adresse que celle réglée.
func TestAdresseUtilisee(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	maintenant := b.h.maintenant().Unix()
	if _, err := b.c.db.Exec(`INSERT INTO machines(nom, statut, type, cree_le, vu_le, adresse_vue) VALUES
		('srv-neuf', 'approuvee', 'agent', 1, ?, 'ingest.exemple.fr'),
		('srv-vieux', 'approuvee', 'agent', 1, ?, 'ancien.exemple.fr'),
		('srv-inconnu', 'approuvee', 'agent', 1, ?, '')`, maintenant, maintenant, maintenant); err != nil {
		t.Fatal(err)
	}
	// Adresse d'ingestion pas encore réglée : la colonne, sans bandeau.
	_, corps, _ := b.get(c, "/machines")
	if !strings.Contains(corps, "<code>ancien.exemple.fr</code>") || strings.Contains(corps, `id="autre-adresse"`) {
		t.Fatal("sans adresse réglée : colonne seule attendue")
	}
	if err := ecrireReglage(context.Background(), b.c.db, "interface",
		`{"fuseau":"Europe/Paris","theme":"auto","menu":"gauche","ingestion":"https://Ingest.exemple.fr:443"}`, "test", time.Now()); err != nil {
		t.Fatal(err)
	}
	_, corps, _ = b.get(c, "/machines")
	if !strings.Contains(corps, "Une machine appelle une autre adresse que ingest.exemple.fr") ||
		!strings.Contains(corps, `<b>srv-vieux</b></a> → <code>ancien.exemple.fr</code>`) || strings.Count(corps, ">autre adresse<") != 1 {
		t.Errorf("bandeau ou pastille « autre adresse » absents ou en trop")
	}
	// Pas compté comme problème (un nom interne peut être voulu).
	if strings.Contains(corps, "Problèmes (1)") {
		t.Error("autre adresse comptée en problème")
	}
	_, corps, _ = b.get(c, "/machines/srv-vieux")
	if !strings.Contains(corps, "l'adresse d'ingestion réglée est ingest.exemple.fr") {
		t.Error("page de la machine : indice absent")
	}
	_, corps, _ = b.get(c, "/machines/srv-neuf")
	if strings.Contains(corps, ">autre adresse<") {
		t.Error("page de la machine : indice à tort")
	}
}

// Revue du 09/12 (M2) : un jeton d'enrôlement (ici de déploiement) se
// révoque depuis « Ajouter une machine », code 2FA demandé ; ensuite plus
// aucune machine ne peut s'en servir.
func TestRevoquerJeton(t *testing.T) {
	b := nouveauBanc(t)
	c, secret := b.premierAdmin("admin", mdpAdmin)
	csrf := b.csrf(c, "/machines/add")
	b.h.avancer(31 * time.Second)
	_, corps, _ := b.post(c, "/machines/token", url.Values{"csrf": {csrf}, "machines": {"5"}, "duree": {"720h"}, "code": {b.code(secret)}})
	if !strings.Contains(corps, "mirador_enrol_") {
		t.Fatal("jeton de déploiement non créé")
	}
	_, corps, _ = b.get(c, "/machines/add")
	if !strings.Contains(corps, "Jetons en cours (1)") || !strings.Contains(corps, "déploiement : 0 / 5 machines") {
		t.Fatal("liste des jetons en cours absente")
	}
	js, _ := flotte.ListerJetonsActifs(context.Background(), b.c.db, b.h.maintenant())
	id := strconv.FormatInt(js[0].ID, 10)
	// Sans code (mode administration fermé) : refusé.
	b.post(c, "/admin-mode/exit", url.Values{"csrf": {b.csrf(c, "/account")}})
	csrf = b.csrf(c, "/machines/add")
	b.post(c, "/machines/token/revoke", url.Values{"csrf": {csrf}, "id": {id}})
	if js, _ := flotte.ListerJetonsActifs(context.Background(), b.c.db, b.h.maintenant()); len(js) != 1 {
		t.Fatal("jeton révoqué sans code 2FA")
	}
	b.h.avancer(31 * time.Second)
	b.post(c, "/machines/token/revoke", url.Values{"csrf": {csrf}, "id": {id}, "code": {b.code(secret)}})
	if js, _ := flotte.ListerJetonsActifs(context.Background(), b.c.db, b.h.maintenant()); len(js) != 0 {
		t.Fatal("jeton toujours actif après révocation")
	}
	var n int
	_ = b.c.db.QueryRow(`SELECT COUNT(*) FROM audit WHERE action = 'jeton_revoque'`).Scan(&n)
	if n != 1 {
		t.Errorf("audit : %d ligne(s)", n)
	}
	// Déjà révoqué : erreur claire, rien ne change.
	b.h.avancer(31 * time.Second)
	if err := flotte.RevoquerJeton(context.Background(), b.c.db, js[0].ID, "admin", b.h.maintenant()); err != flotte.ErrJetonInconnu {
		t.Errorf("seconde révocation : %v", err)
	}
}

// Retour du 29/12 (SPEC § 546) : « 13 problèmes » en haut, 2 en défilant. Un
// seul compte partout ; les paquets de sécurité sont comptés à part ; chaque
// machine dit son problème, aussi dans la présentation « Tableau ».
func TestUnSeulCompteDeProblemes(t *testing.T) {
	nouvelle := func(nom string, vu int64, muette bool, aValider int) vueMachine {
		return vueMachine{InfoMachine: flotte.InfoMachine{Nom: nom, VuLe: vu}, Muette: muette, AValider: aValider}
	}
	ms := []vueMachine{nouvelle("alerte", 1, false, 0), nouvelle("deux", 1, false, 0), nouvelle("disque", 1, false, 0), nouvelle("muette", 1, true, 0),
		nouvelle("paquets", 1, false, 0), nouvelle("valider", 1, false, 4), nouvelle("bien", 1, false, 0)}
	mesures := map[string]*ligneParc{"alerte": {Alertes: 1, AlerteNom: "CPU élevé", AlerteID: 7}, "deux": {Alertes: 2, AlerteNom: "CPU élevé"},
		"disque": {PleinDans: "plein dans 3 j", PaquetsSecurite: 1}, "paquets": {PaquetsSecurite: 3}}
	for i := range ms {
		m := mesures[ms[i].Nom]
		if m != nil {
			ms[i].PaquetsSecurite = m.PaquetsSecurite
		}
		ms[i].PointAttention = problemeMachine(ms[i], m)
	}
	f := lireFiltresMachines("", "", "")
	c, n := calculerCases(ms, mesures, 0), f.compter(ms)
	g := regrouperMachines(ms, f)
	if c.ARegarder != 4 || n.Problemes != 4 || len(g) != 1 || g[0].Problemes != 4 || g[0].Securite != 2 || n.AValider != 1 {
		t.Errorf("case %d, filtre %d, à valider %d, blocs %+v", c.ARegarder, n.Problemes, n.AValider, g)
	}
	if d := c.DetailRegarderL("fr"); d != "alerte : CPU élevé · deux : 2 alertes · disque : disque plein dans 3 j et 1 autre" {
		t.Errorf("détail %q", d)
	}
	if v := lireFiltresMachines("", "valider", ""); !v.garde(ms[5]) || v.garde(ms[0]) {
		t.Error("filtre « À valider »")
	}
	for _, x := range tuilesDe(ms, mesures) {
		if x.Probleme() && len(x.Pastilles()) == 0 {
			t.Errorf("%s : problème sans raison écrite", x.Nom)
		}
	}
	x := tuileMachine{vueMachine: nouvelle("x", 1, true, 1), M: &ligneParc{Alertes: 1, PaquetsSecurite: 1}}
	x.MajEchec = "refusée"
	if r := strings.Join(x.Raisons(), " "); r != "alertes securite valider" {
		t.Errorf("colonne du tableau : %q", r)
	}
}
