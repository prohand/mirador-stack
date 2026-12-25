// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/protocole"
	essais "mirador-stack/internal/sondes"
)

// relevesFw : un relevé de chaque genre pour « fw », et d'autres machines.
const relevesFw = `{"intervalle":"30s","collecteur":{
"snmp":[{"machine":"fw","adresse":"192.168.1.1","prereglage":"standard","version":"2c","communaute":"c"},{"machine":"fw2","adresse":"192.168.1.2","prereglage":"standard","version":"2c","communaute":"c"}],
"unifi":{"machine":"fw","adresse":"https://192.168.1.1","utilisateur":"u","mot_de_passe":"x"},
"leazone":{"machine":"fw","adresse":"https://192.168.1.1","jeton":"lz_exemple_jetondetest"},
"vsphere":[{"machine":"fw","adresse":"https://192.168.1.1","utilisateur":"u","mot_de_passe":"x"}],
"bmc":[{"machine":"fw","protocole":"redfish","adresse":"https://192.168.1.1","utilisateur":"u","mot_de_passe":"x"}],
"prom":[{"machine":"fw","adresse":"http://192.168.1.1:9100","nom":"node"}],
"sauvegardes_api":[{"machine":"fw","logiciel":"veeam","adresse":"https://192.168.1.1:9419","utilisateur":"u","mot_de_passe":"x"}],
"sondes":[{"machine":"fw","adresse":"192.168.1.1:443"},{"machine":"fw2","adresse":"192.168.1.2:443"}],
"syslog":{"ecoute":"192.168.1.30:6514","nom_certificat":"syslog.lan.exemple.org","emetteurs":[{"adresse":"192.168.1.1","machine":"fw"},{"adresse":"192.168.1.2","machine":"fw2"}]},
"netflow":{"ecoute":"192.168.1.30:2055","exportateurs":[{"adresse":"192.168.1.1","machine":"fw"}]}}}`

// nbRelevesFw : relevés de fw dans relevesFw.
const nbRelevesFw = 10

// bancReleves : collecteur « col » avec fw et fw2 rattachés, et relevesFw.
func bancReleves(t *testing.T) (*banc, int64) {
	t.Helper()
	b := nouveauBanc(t)
	_, _ = TokenManuel(ctx, b.db, "col", "admin", t0)
	if _, err := b.db.Exec(`UPDATE machines SET type = 'collecteur' WHERE nom = 'col'`); err != nil {
		t.Fatal(err)
	}
	id, _ := IDMachine(ctx, b.db, "col")
	for _, n := range []string{"fw", "fw2"} {
		if err := CreerEquipement(ctx, b.db, n, id, "admin", t0); err != nil {
			t.Fatal(err)
		}
	}
	if err := DefinirConfig(ctx, b.db, "machine:"+itoa(id), []byte(relevesFw), "admin", t0); err != nil {
		t.Fatal(err)
	}
	return b, id
}

func cite(doc, nom string) int { return strings.Count(doc, `"machine":"`+nom+`"`) }

func (b *banc) reglage(cle string) string {
	var v string
	_ = b.db.QueryRow(`SELECT valeur FROM reglages WHERE cle = ?`, cle).Scan(&v)
	return v
}

// N° 1 : un équipement renommé reste relevé, tout de suite ; supprimé, ses
// relevés partent. Un collecteur renommé garde les siens.
func TestRevue2512RelevesSuivent(t *testing.T) {
	b, id := bancReleves(t)
	doc := func() (string, string) {
		t.Helper()
		d, etag, err := ConfigMachine(ctx, b.db, id)
		if err != nil {
			t.Fatal(err)
		}
		return string(d), etag
	}
	avant, etag := doc()
	if cite(avant, "fw") != nbRelevesFw {
		t.Fatalf("banc : %d relevés de fw : %s", cite(avant, "fw"), avant)
	}
	reveil := attenteSignal()
	if err := Renommer(ctx, b.db, "fw", "pare-feu", "admin", t0); err != nil {
		t.Fatal(err)
	}
	select {
	case <-reveil:
	default:
		t.Error("renommage : collecteur pas réveillé")
	}
	d, e := doc()
	if n := cite(d, "pare-feu"); n != nbRelevesFw || cite(d, "fw") != 0 || cite(d, "fw2") != 3 || e == etag {
		t.Errorf("renommé : %d relevés au nouveau nom, %d à l'ancien : %s", n, cite(d, "fw"), d)
	}
	if !strings.Contains(b.reglage("config_agent:machine:"+itoa(id)), `"intervalle":"30s"`) {
		t.Error("reste de la configuration perdu")
	}
	// Collecteur renommé : même configuration, sondes comprises.
	if err := EnregistrerSondes(ctx, b.db, []essais.Sonde{{Nom: "box", Type: essais.TCP, Cible: "192.168.1.1:443", Depuis: "col", Machine: "pare-feu"}}, "admin", t0); err != nil {
		t.Fatal(err)
	}
	avant, etag = doc()
	if err := Renommer(ctx, b.db, "col", "col-lan", "admin", t0); err != nil {
		t.Fatal(err)
	}
	if d, _ := doc(); d != strings.ReplaceAll(avant, `"depuis":"col"`, `"depuis":"col-lan"`) || !strings.Contains(d, `"services"`) {
		t.Errorf("collecteur renommé\navant %s\naprès %s", avant, d)
	}
	reveil = attenteSignal()
	if err := Supprimer(ctx, b.db, "pare-feu", "admin", t0); err != nil {
		t.Fatal(err)
	}
	select {
	case <-reveil:
	default:
		t.Error("suppression : collecteur pas réveillé")
	}
	v := b.reglage("config_agent:machine:" + itoa(id))
	if cite(v, "pare-feu") != 0 || cite(v, "fw2") != 3 || strings.Contains(v, `"unifi"`) || strings.Contains(v, `"bmc"`) || !strings.Contains(v, `"netflow"`) {
		t.Errorf("après suppression : %s", v)
	}
	if _, err := ConfigEffective(ctx, b.db, id); err != nil {
		t.Errorf("configuration refusée : %v", err)
	}
}

// N° 36 : le reste de ce qui est rangé par nom de machine.
func TestRevue2512ReglagesParNom(t *testing.T) {
	b := nouveauBanc(t)
	for _, n := range []string{"web1", "web10"} {
		_, _ = TokenManuel(ctx, b.db, n, "admin", t0)
	}
	longue := func(nom string) string {
		return CouperCleCyber("ct|" + nom + "|outil|" + strings.Repeat("dossier ", 40))
	}
	for cle, v := range map[string]string{
		"cyber.acceptes": `[{"cle":"port|web1|22","texte":"p","par":"a","le":1},{"cle":"ssh-root|web1","texte":"p","par":"a","le":1},{"cle":"ct|web1|proxy|privilégié","texte":"p","par":"a","le":1},` +
			`{"cle":"port|web10|22","texte":"p","par":"a","le":1},{"cle":"tls|web1","texte":"sonde web1","par":"a","le":1},{"cle":"ct*|web1|x","texte":"conteneur web1","par":"a","le":1},{"cle":"` + longue("web1") + `","texte":"p","par":"a","le":1}]`,
		"parefeu":                `{"web1":{"lecture":"non"},"web10":{"lecture":"auto"}}`,
		"ipam":                   `{"actif":true,"voisins_exclus":["web1","web10"]}`,
		"dependances_conteneurs": "# web1/app -> web1/db (note)\nregroupement: oui\nweb1/app  ->  web1/db\nweb10/app -> db\nweb10/x → web1/db | sonde:web1\nweb10/x -> sonde:web1",
	} {
		if _, err := b.db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le) VALUES (?, ?, 1)`, cle, v); err != nil {
			t.Fatal(err)
		}
	}
	if err := Renommer(ctx, b.db, "web1", "proxy", "admin", t0); err != nil {
		t.Fatal(err)
	}
	attendre := func(cle string, presents, absents []string) {
		t.Helper()
		v := b.reglage(cle)
		for _, x := range presents {
			if !strings.Contains(v, x) {
				t.Errorf("%s : %q absent de %s", cle, x, v)
			}
		}
		for _, x := range absents {
			if strings.Contains(v, x) {
				t.Errorf("%s : %q reste dans %s", cle, x, v)
			}
		}
	}
	attendre("cyber.acceptes", []string{`"port|proxy|22"`, `"ssh-root|proxy"`, `"ct|proxy|proxy|privilégié"`, `"port|web10|22"`, `"tls|web1"`, `"ct*|web1|x"`,
		`"` + longue("web1") + `"`, `"machine":"proxy","avant":"web1"`}, []string{`"port|web1|22"`, `"ssh-root|web1"`})
	attendre("parefeu", []string{`"proxy":{"lecture":"non"}`, `"web10"`}, []string{`"web1"`})
	attendre("ipam", []string{`["proxy","web10"]`, `"actif":true`}, nil)
	attendre("dependances_conteneurs", []string{"# web1/app -> web1/db (note)\n", "regroupement: oui\n", "\nproxy/app  ->  proxy/db\n", "\nweb10/x → proxy/db | sonde:web1\n"}, []string{"\nweb1/app"})
	// Une nouvelle « web1 » n'hérite de rien, et la suppression retire tout.
	if err := Renommer(ctx, b.db, "proxy", "p2", "admin", t0); err != nil {
		t.Fatal(err)
	}
	attendre("cyber.acceptes", []string{`"machine":"p2","avant":"web1"`, `"port|p2|22"`}, []string{`"machine":"proxy"`})
	if err := Supprimer(ctx, b.db, "p2", "admin", t0); err != nil {
		t.Fatal(err)
	}
	attendre("cyber.acceptes", []string{`"port|web10|22"`, `"tls|web1"`, `"ct*|web1|x"`}, []string{"p2", "outil"})
	attendre("parefeu", []string{`"web10"`}, []string{"p2"})
	attendre("ipam", []string{`["web10"]`}, []string{"p2"})
	attendre("dependances_conteneurs", []string{"regroupement: oui\nweb10/app -> db\nweb10/x -> sonde:web1"}, []string{"p2"})
}

// N° 35 : vague qui suit une machine renommée ; vague vidée = pause, et
// « Reprendre » passe outre.
func TestRevue2512Vagues(t *testing.T) {
	b := nouveauBanc(t)
	for _, q := range []string{
		`INSERT INTO versions_binaires(produit, version, architecture, sha256, taille, signature, publiee_le) VALUES ('mirador-agent', '0.7.0', 'amd64', 'x', 1, 'x', 1)`,
		`INSERT INTO machines(id, nom, statut, version_agent, cree_le, vu_le, battement_le) VALUES (1, 'essai', 'approuvee', '0.6.0', 0, 0, ` + strconv.FormatInt(t0.Unix(), 10) + `), (2, 'autre', 'approuvee', '0.6.0', 0, 0, ` + strconv.FormatInt(t0.Unix(), 10) + `)`,
	} {
		if _, err := b.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := LancerDeploiement(ctx, b.db, "0.7.0", []Vague{{Genre: "machine", Valeur: "essai"}}, "admin", t0); err != nil {
		t.Fatal(err)
	}
	if err := Renommer(ctx, b.db, "essai", "labo", "admin", t0); err != nil {
		t.Fatal(err)
	}
	d, _ := LireDeploiement(ctx, b.db)
	if d.Vagues[0].Valeur != "labo" {
		t.Errorf("vague de la machine renommée : %+v", d.Vagues[0])
	}
	// La machine d'essai disparaît : rien n'est éprouvé, le parc attend.
	if err := Supprimer(ctx, b.db, "labo", "admin", t0); err != nil {
		t.Fatal(err)
	}
	for _, m := range []int{1, 40, 80} {
		if _, err := AvancerDeploiement(ctx, b.db, t0.Add(time.Duration(m)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	d, _ = LireDeploiement(ctx, b.db)
	if g, _ := CibleGlobale(ctx, b.db); !d.Pause || g == "0.7.0" {
		t.Fatalf("vague vide : pause %v, cible du parc %q", d.Pause, g)
	}
	if err := PauseDeploiement(ctx, b.db, false, "admin", t0.Add(90*time.Minute)); err != nil {
		t.Fatal(err)
	}
	for _, m := range []int{91, 130} {
		_, _ = AvancerDeploiement(ctx, b.db, t0.Add(time.Duration(m)*time.Minute))
	}
	if g, _ := CibleGlobale(ctx, b.db); g != "0.7.0" {
		t.Errorf("« Reprendre » : cible du parc %q", g)
	}
}

// N° 18 : une rafale de conteneurs ou de services ne fait pas perdre une
// connexion SSH, ni une panne.
func TestRevue2512EvenementsSepares(t *testing.T) {
	b := nouveauBanc(t)
	token, _ := TokenManuel(ctx, b.db, "pc", "admin", t0)
	token2, _ := TokenManuel(ctx, b.db, "pc2", "admin", t0) // débit général à part
	poster := func(corps string) int {
		return b.requete(http.MethodPost, protocole.CheminEvenement, token, []byte(corps), "").Code
	}
	refus := 0
	for i := 0; i < 40; i++ {
		if poster(`{"type":"docker-etat","objet":"web","texte":"start"}`) == http.StatusTooManyRequests {
			refus++
		}
	}
	if refus != 10 {
		t.Errorf("conteneurs : %d refus (10 attendus)", refus)
	}
	if c := poster(`{"type":"service","objet":"nginx.service","texte":"en échec"}`); c != http.StatusNoContent {
		t.Errorf("panne après une rafale de conteneurs : %d", c)
	}
	token = token2
	for i := 0; i < 40; i++ {
		poster(`{"type":"oom","texte":"1 processus tué(s)"}`)
	}
	if c := poster(`{"type":"ssh","objet":"203.0.113.9","texte":"alice · publickey"}`); c != http.StatusNoContent {
		t.Errorf("connexion SSH refusée : %d", c)
	}
}

// N° 72 : fichier temporaire d'une publication interrompue : effacé après
// une heure ; une publication en cours n'est pas gênée.
func TestRevue2512MenageTemporaires(t *testing.T) {
	b := nouveauBanc(t)
	dossier := t.TempDir()
	f, err := ecrireTemporaire(dossier, "mirador-agent-0.7.0-linux-amd64", []byte("x"))
	if err != nil {
		t.Fatal(err)
	}
	vieux, recent, autre := f, filepath.Join(dossier, ".mirador-collector-0.7.0-linux-arm.tmp-12"), filepath.Join(dossier, ".autre.tmp-12")
	for p, age := range map[string]time.Duration{vieux: 2 * time.Hour, recent: time.Minute, autre: 48 * time.Hour} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, t0.Add(-age), t0.Add(-age)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := NettoyerVersions(ctx, b.db, dossier, "systeme", t0); err != nil {
		t.Fatal(err)
	}
	for p, reste := range map[string]bool{vieux: false, recent: true, autre: true} {
		if _, err := os.Stat(p); (err == nil) != reste {
			t.Errorf("%s : reste %v attendu", filepath.Base(p), reste)
		}
	}
}
