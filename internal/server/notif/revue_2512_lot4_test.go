// SPDX-License-Identifier: GPL-3.0-or-later

package notif

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"crypto/tls"
	"crypto/x509"

	"mirador-stack/internal/server/alertes"
)

// n° 2 : un silence posé sur une alerte (page, bouton Telegram, action de
// groupe) taisait aussi les autres alertes de la même règle sur la machine,
// ou toutes les applications. Il doit viser l'objet précis, et continuer de
// couvrir la même alerte quand elle revient avec une autre valeur.
func TestSilenceViseLAlerte(t *testing.T) {
	t0 := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		nom, regle     string
		visee          []string
		revient, autre []string // la même plus tard (couverte) ; une autre (pas couverte)
		instance       string
	}{
		{"sonde", "SondeEnEchec", []string{"sonde", "Site A", "type", "http", "cible", "https://a.exemple.org"},
			[]string{"sonde", "Site A", "type", "http", "cible", "https://a.exemple.org/etat"},
			[]string{"sonde", "Site B", "type", "http", "cible", "https://b.exemple.org"}, "collecteur"},
		{"application", "ApplicationEnPanne", []string{"service", "Photos"}, []string{"service", "Photos"}, []string{"service", "Courriel"}, ""},
		{"tâche", "TacheEnEchec", []string{"source", "systemd", "tache", "sauve"}, []string{"source", "systemd", "tache", "sauve"},
			[]string{"source", "systemd", "tache", "purge"}, "srv1"},
		{"adresse", "SuiteSuspecte", []string{"adresse", "203.0.113.5", "utilisateur", "root", "raison", "liste", "detail", "ssh"},
			[]string{"adresse", "203.0.113.5", "utilisateur", "root", "raison", "liste, heure", "detail", "ssh, sudo"},
			[]string{"adresse", "203.0.113.9", "utilisateur", "root", "raison", "liste", "detail", "ssh"}, "srv1"},
		{"compte modifié : le détail seul la reconnaît", "CompteModifie", []string{"detail", "compte alice ajouté"},
			[]string{"detail", "compte alice ajouté"}, []string{"detail", "compte intrus ajouté"}, "srv1"},
		{"mise à jour ratée", "MiseAJourAgentEchouee", []string{"version", "1.2.3"}, []string{"version", "1.2.4"}, nil, "srv1"},
		{"webhook", "WebhookEntrantCritique", []string{"webhook", "Grafana", "cle", "k1", "titre", "3 erreurs", "gravite", "critical", "job", "mirador"},
			[]string{"webhook", "Grafana", "cle", "k1", "titre", "5 erreurs", "gravite", "critical", "job", "mirador"},
			[]string{"webhook", "Grafana", "cle", "k2", "titre", "3 erreurs", "gravite", "critical", "job", "mirador"}, "srv1"},
		{"port de commutateur", "LienPlusLent", []string{"ifName", "Gi0/1", "ifIndex", "3", "job", "snmp", "site", "lyon"},
			[]string{"ifName", "Gi0/1", "ifIndex", "7", "job", "snmp", "site", "paris"},
			[]string{"ifName", "Gi0/2", "ifIndex", "4", "job", "snmp", "site", "lyon"}, "sw1"},
		{"site web", "TraficWebErreurs", []string{"site", "a.exemple.org", "serveur", "nginx"}, []string{"site", "a.exemple.org", "serveur", "nginx"},
			[]string{"site", "b.exemple.org", "serveur", "nginx"}, "web1"},
		{"disque", "DisquePlein", []string{"mountpoint", "/", "device", "sda1"}, []string{"mountpoint", "/", "device", "sda1"},
			[]string{"mountpoint", "/home", "device", "sda2"}, "srv1"},
	} {
		a := alerte(1, c.regle, "warning", c.instance, t0, c.visee...)
		sel := SelecteurAlerte(&a)
		fs, err := LireSelecteur(sel)
		if err != nil {
			t.Fatalf("%s : %v", c.nom, err)
		}
		if !correspond(fs, a.Etiquettes) {
			t.Errorf("%s : %s ne couvre pas l'alerte", c.nom, sel)
		}
		if b := alerte(2, c.regle, "critical", c.instance, t0, c.revient...); !correspond(fs, b.Etiquettes) {
			t.Errorf("%s : %s ne couvre plus la même alerte revenue (%s)", c.nom, sel, b.Etiquettes)
		}
		if c.autre == nil {
			continue
		}
		if b := alerte(3, c.regle, "warning", c.instance, t0, c.autre...); correspond(fs, b.Etiquettes) {
			t.Errorf("%s : %s tait aussi %s", c.nom, sel, b.Etiquettes)
		}
	}
}

// n° 2 : une adresse avec identifiants ou jeton n'est jamais écrite dans un
// silence, qui vise quand même ce seul test ; une étiquette énorme ne le
// fait pas refuser.
func TestSilenceSansSecret(t *testing.T) {
	t0 := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	check := func(cible, nom string) (string, func(cible, nom string) bool) {
		a := alerte(1, "SiteInjoignable", "critical", "web1", t0, "type", "web", "cible", cible, "nom", nom)
		sel := SelecteurAlerte(&a)
		fs, err := LireSelecteur(sel)
		if err != nil {
			t.Fatal(err)
		}
		return sel, func(cible, nom string) bool {
			b := alerte(2, "SiteInjoignable", "critical", "web1", t0, "type", "web", "cible", cible, "nom", nom)
			return correspond(fs, b.Etiquettes)
		}
	}
	sel, couvre := check("https://moi:pass-invente@a.exemple.org/etat?cle=jeton-invente", "moi:pass-invente@a.exemple.org/etat_cle_jeton-invente")
	if strings.Contains(sel, "invente") || strings.Contains(sel, "moi") {
		t.Errorf("secret dans le silence : %s", sel)
	}
	if !couvre("https://moi:pass-invente@a.exemple.org/etat?cle=jeton-invente", "x") || couvre("https://b.exemple.org/etat", "b.exemple.org/etat") {
		t.Errorf("mauvaise cible : %s", sel)
	}
	a := alerte(1, "X", "warning", "srv1", t0, "nom", "court", "zone", strings.Repeat("z", TailleMaxSelecteur))
	if _, err := LireSelecteur(SelecteurAlerte(&a)); err != nil {
		t.Errorf("étiquette énorme : %v", err)
	}
}

// canalDifficile : refuse les messages d'un groupe (ou tout, en panne).
type canalDifficile struct {
	nom    string
	mu     sync.Mutex
	refuse []string // groupes toujours refusés
	panne  bool     // n'envoie plus rien, mais répond aux vérifications
	recus  []string // groupes reçus
}

func (c *canalDifficile) Nom() string                    { return c.nom }
func (c *canalDifficile) Verifier(context.Context) error { return nil }
func (c *canalDifficile) Envoyer(_ context.Context, m *Message, _ Mise) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.panne || slices.Contains(c.refuse, m.Groupe) {
		return errors.New(c.nom + " : refusé")
	}
	c.recus = append(c.recus, m.Groupe)
	return nil
}

type bancPostier struct {
	*Postier
	db      *sql.DB
	horloge time.Time
}

// tours : n tours de 5 s.
func (b *bancPostier) tours(n int) {
	for range n {
		b.horloge = b.horloge.Add(5 * time.Second)
		b.Tour(context.Background())
	}
}

func (b *bancPostier) alerte(groupe string) {
	b.Envoyer(context.Background(), &Message{Le: b.horloge, Groupe: groupe, Gravite: alertes.Critique, Type: TypeAlerte, Nouvelles: 1,
		Actives: []alertes.Alerte{alerte(1, "X", alertes.Critique, groupe, b.horloge)}}, nil)
}

func (b *bancPostier) compter(t *testing.T, ou string, args ...any) (n int) {
	t.Helper()
	if err := b.db.QueryRow(`SELECT count(*) FROM envois WHERE `+ou, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// postierTest : Telegram principal, ntfy en secours s'il est donné.
func postierTest(t *testing.T, tg, nt Canal, changer func(*Reglages)) *bancPostier {
	t.Helper()
	ctx := context.Background()
	b := &bancPostier{db: baseTest(t), horloge: time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)}
	r := ReglagesDefaut()
	r.Mode = Actif
	r.Canaux.Telegram = &Telegram{Actif: true, Jeton: jetonTest, Chat: "-1001234"}
	canaux := map[string]Canal{NomTelegram: tg}
	if nt != nil {
		r.Canaux.Ntfy = &Ntfy{Actif: true, URL: "https://ntfy.example.org/mirador"}
		r.Canaux.Secours = NomNtfy
		canaux[NomNtfy] = nt
	}
	if changer != nil {
		changer(&r)
	}
	if err := EcrireReglages(ctx, b.db, r, cleTest, "test", b.horloge); err != nil {
		t.Fatal(err)
	}
	var err error
	b.Postier, err = NouveauPostier(ctx, OptionsPostier{DB: b.db, Cle: cleTest, Maintenant: func() time.Time { return b.horloge },
		DerniereEvaluationOK: func() time.Time { return b.horloge },
		Fabrique:             func(*Canaux, []byte) (map[string]Canal, error) { return canaux, nil }})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// n° 12 : un message que le canal refuse toujours bloquait toute la file, et
// faisait passer le canal pour en panne puis revenu, en boucle.
func TestFileMessageRefuse(t *testing.T) {
	tg := &canalDifficile{nom: NomTelegram, refuse: []string{"refuse1", "refuse2"}, panne: true}
	b := postierTest(t, tg, nil, nil)
	for _, g := range []string{"refuse1", "refuse2", "a", "b", "c"} {
		b.alerte(g)
	}
	tg.panne = false
	b.tours(180) // 15 min : le temps que le canal soit vu revenu
	if !strings.Contains(strings.Join(tg.recus, ","), "a,b,c") || b.TailleFile(context.Background()) != 2 {
		t.Fatalf("reçus %v, file %d", tg.recus, b.TailleFile(context.Background()))
	}
	// Seuls dans la file, rien d'autre ne passe : gardés, sans fausse panne.
	b.tours(720)
	if b.TailleFile(context.Background()) != 2 {
		t.Errorf("abandonnés sans qu'un autre message soit passé")
	}
	// D'autres messages passent : abandonnés, et c'est noté avec le texte.
	for i := range 24 {
		b.alerte(fmt.Sprint("suivant", i))
		b.tours(60)
	}
	if n := b.TailleFile(context.Background()); n != 0 {
		t.Errorf("file : %d", n)
	}
	if n := b.compter(t, `canal = 'file' AND statut = 'echec' AND erreur LIKE 'message abandonné : refusé % fois%' AND texte != ''`); n != 2 {
		t.Errorf("%d abandon(s) noté(s), 2 attendus", n)
	}
	if n := b.compter(t, `type IN ('panne_canal', 'retour_canal') AND statut = 'ok'`); n > 2 {
		t.Errorf("le canal a oscillé : %d messages panne / retour", n)
	}
	if n := b.compter(t, `canal = 'telegram' AND statut = 'echec'`); n > 120 {
		t.Errorf("%d échecs notés", n)
	}
}

// n° 12 : une panne générale, même longue ou qui va et vient, ne fait perdre
// aucun message ; le principal en panne n'abandonne pas ce que le secours refuse.
func TestFilePanneGenerale(t *testing.T) {
	tg := &canalDifficile{nom: NomTelegram, panne: true}
	nt := &canalDifficile{nom: NomNtfy, refuse: []string{"long"}}
	b := postierTest(t, tg, nil, nil)
	for i := range 30 {
		b.alerte(fmt.Sprint("m", i))
	}
	b.tours(12 * 60 * 3) // 3 h
	if n := b.TailleFile(context.Background()); n < 30 {
		t.Fatalf("file : %d", n)
	}
	if n := b.compter(t, `canal = 'telegram' AND statut = 'echec' AND groupe LIKE 'm%'`); n > 500 {
		t.Errorf("%d échecs écrits en 3 h de panne", n)
	}
	tg.panne = false
	b.tours(20)
	for i := range 30 {
		if !slices.Contains(tg.recus, fmt.Sprint("m", i)) {
			t.Errorf("m%d perdu", i)
		}
	}
	tg = &canalDifficile{nom: NomTelegram, panne: true}
	b = postierTest(t, tg, nt, nil)
	b.alerte("long")
	for i := range 24 {
		b.alerte(fmt.Sprint("autre", i))
		b.tours(60)
	}
	if b.TailleFile(context.Background()) == 0 {
		t.Error("abandonné alors que le canal principal est en panne")
	}
	tg.panne = false
	b.tours(12 * 20)
	if !slices.Contains(tg.recus, "long") {
		t.Errorf("pas parti au retour du principal : %v", tg.recus)
	}
}

// n° 12 : un message illisible ne reste pas dans la file pour toujours.
func TestFileMessageIllisible(t *testing.T) {
	tg := &canalDifficile{nom: NomTelegram, panne: true}
	b := postierTest(t, tg, nil, nil)
	if _, err := b.db.Exec(`INSERT INTO file_notifications(cree_le, gravite, message) VALUES (1, 'info', 'pas du json')`); err != nil {
		t.Fatal(err)
	}
	b.alerte("a")
	tg.panne = false
	b.tours(1)
	if n := b.TailleFile(context.Background()); n != 0 || !slices.Contains(tg.recus, "a") || b.compter(t, `canal = 'file' AND erreur LIKE '%illisible%'`) != 1 {
		t.Errorf("file %d, reçus %v", n, tg.recus)
	}
}

// n° 13 : une alerte sans valeur « normale » (division par zéro) est gardée
// en file comme les autres, et s'écrit dans un webhook JSON.
func TestValeurInfinieGardee(t *testing.T) {
	tg := &canalDifficile{nom: NomTelegram, panne: true}
	b := postierTest(t, tg, nil, nil)
	a := alerte(1, "Ratio", alertes.Critique, "srv1", b.horloge)
	a.Valeur, a.ValeurDebut, a.ValeurMax = math.Inf(1), math.NaN(), math.Inf(-1)
	m := &Message{Le: b.horloge, Groupe: "ratio", Gravite: alertes.Critique, Type: TypeAlerte, Nouvelles: 1, Actives: []alertes.Alerte{a}}
	b.Envoyer(context.Background(), m, nil)
	if n := b.TailleFile(context.Background()); n != 1 {
		t.Fatalf("file : %d", n)
	}
	if !math.IsInf(m.Actives[0].Valeur, 1) {
		t.Error("le message d'origine a été changé")
	}
	tg.panne = false
	b.tours(1)
	if !slices.Contains(tg.recus, "ratio") {
		t.Error("message gardé jamais reparti")
	}
	c, err := corpsWebhook(FormatJSON, m, Mise{})
	if err != nil || !json.Valid(c) {
		t.Errorf("webhook : %v", err)
	}
}

// n° 65 : le secours en panne au moment d'une escalade la reçoit à son
// retour, une fois, sans second message sur le principal ; plus du tout si
// l'alerte est finie entre-temps.
func TestEscaladeGardeePourLeSecours(t *testing.T) {
	ctx := context.Background()
	for _, finie := range []bool{false, true} {
		tg, nt := &canalDifficile{nom: NomTelegram}, &canalDifficile{nom: NomNtfy, panne: true}
		b := postierTest(t, tg, nt, nil)
		if _, err := b.db.Exec(`INSERT INTO alertes(id, regle, etiquettes, gravite, etat, debut) VALUES (1, 'X', '{}', 'critical', 'active', 0)`); err != nil {
			t.Fatal(err)
		}
		m := &Message{Le: b.horloge, Groupe: "esc", Gravite: alertes.Critique, Type: TypeRappel, Escalade: true,
			Actives: []alertes.Alerte{alerte(1, "X", alertes.Critique, "srv1", b.horloge)}}
		b.Envoyer(ctx, m, nil)
		b.tours(24)
		if b.TailleFile(ctx) != 1 || m.SecoursSeul {
			t.Fatalf("file %d", b.TailleFile(ctx))
		}
		if finie {
			_, _ = b.db.Exec(`UPDATE alertes SET etat = 'resolue'`)
		}
		nt.panne = false
		b.tours(24)
		recus := func(c *canalDifficile) (n int) {
			for _, g := range c.recus {
				if g == "esc" {
					n++
				}
			}
			return n
		}
		attendu := 1
		if finie {
			attendu = 0
		}
		if recus(tg) != 1 || recus(nt) != attendu || b.TailleFile(ctx) != 0 {
			t.Errorf("finie=%v : principal %d, secours %d, file %d", finie, recus(tg), recus(nt), b.TailleFile(ctx))
		}
	}
}

// n° 16 : un switch sans site est sur celui du collecteur qui le relève.
func TestDestinataireSiteDuCollecteur(t *testing.T) {
	ctx := context.Background()
	db := baseTest(t)
	for _, q := range []string{
		`INSERT INTO machines(id, nom, statut, site, cree_le) VALUES (1, 'collecteur', 'approuvee', 'lyon', 1), (2, 'switch', 'approuvee', '', 1), (3, 'borne', 'approuvee', 'paris', 1), (4, 'seul', 'approuvee', '', 1)`,
		`INSERT INTO equipements_collecteur(machine_id, collecteur_id, rattache_le) VALUES (2, 1, 0), (3, 1, 0)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	app, err := appartenance(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(app); got != "map[borne:[site:paris] collecteur:[site:lyon] switch:[site:lyon]]" {
		t.Error(got)
	}
	m := &Message{Actives: []alertes.Alerte{alerte(1, "X", alertes.Critique, "switch", time.Unix(1, 0))}, Nouvelles: 1}
	if m.pourCible("site:lyon", app) == nil {
		t.Error("alerte du switch pas envoyée au destinataire de son site")
	}
}

// n° 17 : pendant les heures calmes, un avertissement ne sonne pas non plus
// sur ntfy, Gotify et Pushover ; une alerte critique, si. Le jour : inchangé.
func TestHeuresCalmesPriorites(t *testing.T) {
	var prio string
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { prio = r.Header.Get("Priority") }))
	defer srv.Close()
	nt := &ntfy{url: srv.URL, client: srv.Client()}
	var enCours func(*Message, Mise) error
	b := postierTest(t, canalCorps{&enCours}, nil, nil)
	jour := time.Date(2026, 12, 25, 14, 0, 0, 0, time.UTC)
	nuit := time.Date(2026, 12, 25, 2, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		nom, gravite, typ         string
		quand                     time.Time
		son                       bool
		ntfy, gotify, pushoverVal string
	}{
		{"avertissement, jour", alertes.Avertissement, TypeAlerte, jour, false, "default", "5", "0"},
		{"avertissement, nuit", alertes.Avertissement, TypeAlerte, nuit, false, "low", "2", "-1"},
		{"info, nuit", alertes.Info, TypeAlerte, nuit, false, "low", "2", "-1"},
		{"critique, nuit", alertes.Critique, TypeAlerte, nuit, true, "urgent", "8", "1"},
		{"rappel critique, nuit", alertes.Critique, TypeRappel, nuit, false, "high", "8", "1"},
		{"fin d'une critique, nuit", alertes.Critique, TypeResolution, nuit, false, "low", "2", "-1"},
		{"fin d'une critique, jour", alertes.Critique, TypeResolution, jour, false, "high", "8", "1"},
	} {
		m := &Message{Le: c.quand, Gravite: c.gravite, Type: c.typ, Son: c.son, Actives: []alertes.Alerte{alerte(1, "X", c.gravite, "srv1", c.quand)}}
		envoyer := func(nom string, f func(*Message, Mise) error) {
			b.horloge, enCours = c.quand, f
			if present, err := b.envoyerPar(context.Background(), NomTelegram, m, Mise{}); !present || err != nil {
				t.Fatalf("%s, %s : %v", c.nom, nom, err)
			}
		}
		envoyer("ntfy", func(m *Message, o Mise) error { return nt.Envoyer(context.Background(), m, o) })
		if prio != c.ntfy {
			t.Errorf("%s : ntfy %s, attendu %s", c.nom, prio, c.ntfy)
		}
		for format, attendu := range map[string]string{FormatGotify: c.gotify, FormatPushover: c.pushoverVal} {
			var corps struct{ Priority json.Number }
			envoyer(format, func(m *Message, o Mise) error {
				b, err := corpsWebhook(format, m, o)
				if err != nil {
					return err
				}
				return json.Unmarshal(b, &corps)
			})
			if corps.Priority.String() != attendu {
				t.Errorf("%s : %s %s, attendu %s", c.nom, format, corps.Priority, attendu)
			}
		}
	}
}

type canalCorps struct{ f *func(*Message, Mise) error }

func (c canalCorps) Nom() string                                         { return NomTelegram }
func (c canalCorps) Verifier(context.Context) error                      { return nil }
func (c canalCorps) Envoyer(_ context.Context, m *Message, o Mise) error { return (*c.f)(m, o) }

// serveurSMTP : faux serveur TLS. refusees : adresses refusées ; il coupe
// après avoir accepté le message, sans répondre à QUIT.
func serveurSMTP(t *testing.T, refusees ...string) (e *email, acceptes func() []string) {
	t.Helper()
	https := httptest.NewUnstartedServer(nil) // pour son certificat (127.0.0.1)
	https.StartTLS()
	https.Close()
	l, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: https.TLS.Certificates, MinVersion: tls.VersionTLS12})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	racines := x509.NewCertPool()
	racines.AddCert(https.Certificate())
	var mu sync.Mutex
	var recus []string
	servir := func(c net.Conn) {
		defer c.Close()
		lu := bufio.NewReader(c)
		dire := func(s string) { _, _ = io.WriteString(c, s+"\r\n") }
		dire("220 test")
		var pour []string
		for {
			ligne, err := lu.ReadString('\n')
			if err != nil {
				return
			}
			switch ligne = strings.TrimSpace(ligne); {
			case strings.HasPrefix(ligne, "EHLO"):
				dire("250 test")
			case strings.HasPrefix(ligne, "RCPT"):
				if slices.ContainsFunc(refusees, func(a string) bool { return strings.Contains(ligne, a) }) {
					dire("550 inconnue")
					continue
				}
				pour = append(pour, ligne)
				dire("250 ok")
			case ligne == "DATA":
				dire("354 envoyer")
				for {
					if x, err := lu.ReadString('\n'); err != nil || strings.TrimSpace(x) == "." {
						break
					}
				}
				mu.Lock()
				recus = append(recus, strings.Join(pour, " "))
				mu.Unlock()
				dire("250 accepté")
				return // coupe : QUIT sans réponse
			case ligne == "QUIT":
				return
			default:
				dire("250 ok")
			}
		}
	}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go servir(c)
		}
	}()
	return &email{prive: true, racines: racines, cfg: Email{Serveur: l.Addr().String(), Securite: "tls", De: "mirador@exemple.org",
		A: []string{"a@exemple.org", "b@exemple.org"}}}, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(recus)
	}
}

// n° 14 : un message accepté n'est pas un échec parce que le serveur coupe
// ensuite (il repartait une deuxième fois).
func TestEmailServeurQuiCoupe(t *testing.T) {
	e, acceptes := serveurSMTP(t)
	m := &Message{Le: time.Now(), Gravite: alertes.Critique, Type: TypeAlerte, Actives: []alertes.Alerte{alerte(1, "X", alertes.Critique, "srv1", time.Now())}}
	if err := e.Envoyer(context.Background(), m, Mise{}); err != nil {
		t.Errorf("message accepté, erreur : %v", err)
	}
	if n := len(acceptes()); n != 1 {
		t.Errorf("%d message(s) accepté(s)", n)
	}
	if err := e.Verifier(context.Background()); err != nil {
		t.Errorf("vérification : %v", err)
	}
}

// n° 15 : une adresse refusée ne prive pas les autres du message ; c'est dit
// dans l'historique, sans panne du canal.
func TestEmailUneAdresseRefusee(t *testing.T) {
	e, acceptes := serveurSMTP(t, "a@exemple.org")
	b := postierTest(t, e, nil, nil)
	b.alerte("mail")
	if l := acceptes(); len(l) != 1 || !strings.Contains(l[0], "b@exemple.org") {
		t.Fatalf("acceptés : %v", l)
	}
	if n := b.TailleFile(context.Background()); n != 0 {
		t.Errorf("gardé en file : il repartirait chez ceux qui l'ont reçu")
	}
	if n := b.compter(t, `statut = 'ok' AND erreur = 'e-mail parti, sauf pour : a@exemple.org'`); n != 1 {
		t.Error("adresse refusée pas dite dans l'historique")
	}
	e, acceptes = serveurSMTP(t, "a@exemple.org", "b@exemple.org")
	if err := e.Envoyer(context.Background(), &Message{Le: time.Now(), Systeme: "essai"}, Mise{}); err == nil || len(acceptes()) != 0 {
		t.Errorf("toutes refusées : %v", err)
	}
}

// n° 63 : « Prendre en charge » retire seulement les boutons de cette alerte.
func TestClavierGardeLesAutresAlertes(t *testing.T) {
	ctx := context.Background()
	db := baseTest(t)
	horloge := time.Now()
	clavier := `{"inline_keyboard": [[{"text": "✔ A", "callback_data": "ack:3"}, {"text": "🔕", "callback_data": "sil:3"}, {"text": "↗", "url": "https://mirador.exemple/alerts/3"}],
		[{"text": "✔ B", "callback_data": "ack:4"}, {"text": "🔕", "callback_data": "sil:4"}],
		[{"text": "✔ C", "callback_data": "ack:33"}, {"text": "🔕", "callback_data": "sil:33"}]]}`
	clic := func(maj int, donnee string) string {
		return fmt.Sprintf(`{"update_id": %d, "callback_query": {"id": "c", "data": %q, "from": {"id": 42}, "message": {"message_id": 7, "chat": {"id": -1001234}, "reply_markup": %s}}}`, maj, donnee, clavier)
	}
	var mu sync.Mutex
	var claviers []string
	servi := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		b, _ := io.ReadAll(r.Body)
		if strings.HasSuffix(r.URL.Path, "/getUpdates") && !servi {
			servi = true
			_, _ = io.WriteString(w, `{"ok":true,"result":[`+clic(1, "ack:3")+","+clic(2, "sil:4")+`]}`)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/editMessageReplyMarkup") {
			claviers = append(claviers, string(b))
		}
		_, _ = io.WriteString(w, `{"ok":true,"result":[]}`)
	}))
	defer srv.Close()
	avant := APITelegram
	APITelegram = srv.URL
	defer func() { APITelegram = avant }()
	r := ReglagesDefaut()
	r.Mode, r.Canaux.ReseauPrive = Actif, true
	r.Canaux.Telegram = &Telegram{Actif: true, Jeton: jetonTest, Chat: "-1001234", Acquitter: true}
	if err := EcrireReglages(ctx, db, r, cleTest, "test", horloge); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int{3, 4, 33} {
		if _, err := db.Exec(`INSERT INTO alertes(id, regle, etiquettes, gravite, etat, debut) VALUES (?, 'X', '{"instance":"srv1"}', 'critical', 'active', 0)`, id); err != nil {
			t.Fatal(err)
		}
	}
	p, err := NouveauPostier(ctx, OptionsPostier{DB: db, Cle: cleTest, Maintenant: func() time.Time { return horloge }, DerniereEvaluationOK: time.Now})
	if err != nil {
		t.Fatal(err)
	}
	p.Tour(ctx)
	mu.Lock()
	defer mu.Unlock()
	if len(claviers) != 2 {
		t.Fatalf("claviers : %q", claviers)
	}
	for i, c := range []struct{ garde, retire string }{{"ack:4 sil:4 ack:33 sil:33", `ack:3" sil:3" alerts/3`}, {"ack:33 sil:33", `ack:3" ack:4 sil:4`}} {
		for _, x := range strings.Fields(c.garde) {
			if !strings.Contains(claviers[i], x) {
				t.Errorf("clavier %d : %s retiré à tort (%s)", i, x, claviers[i])
			}
		}
		for _, x := range strings.Fields(c.retire) {
			if strings.Contains(claviers[i], x) {
				t.Errorf("clavier %d : %s encore là", i, x)
			}
		}
	}
}
