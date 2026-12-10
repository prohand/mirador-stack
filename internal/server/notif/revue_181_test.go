// SPDX-License-Identifier: GPL-3.0-or-later

package notif

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"mirador-stack/internal/adresses"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/secrets"
)

// Revue du 10/12 (SPEC § 181) : postier et canaux.

// TestMain : les serveurs simulés des tests écoutent sur 127.0.0.1. La
// boucle locale, refusée en production même avec « réseau local permis »,
// est donc permise ici ; le lien local reste refusé.
// TestNumeroteurListeCommune vérifie la vraie règle.
func TestMain(m *testing.M) {
	refusReseauLocal = adresses.LienLocal
	os.Exit(m.Run())
}

// journalTest : messages du journal, pour compter les répétitions.
type journalTest struct {
	mu   sync.Mutex
	msgs []string
}

func (j *journalTest) Enabled(context.Context, slog.Level) bool { return true }
func (j *journalTest) Handle(_ context.Context, r slog.Record) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.msgs = append(j.msgs, r.Message)
	return nil
}
func (j *journalTest) WithAttrs([]slog.Attr) slog.Handler { return j }
func (j *journalTest) WithGroup(string) slog.Handler      { return j }

func (j *journalTest) compter(morceau string) int {
	j.mu.Lock()
	defer j.mu.Unlock()
	n := 0
	for _, m := range j.msgs {
		if strings.Contains(m, morceau) {
			n++
		}
	}
	return n
}

// ecrireBrut : réglages écrits sans validation, comme une ancienne version
// les acceptait (secrets à chiffrer à la main).
func ecrireBrut(t *testing.T, db *sql.DB, r Reglages) {
	t.Helper()
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := db.ExecContext(ctx, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, 0, 'test')
		ON CONFLICT(cle) DO UPDATE SET valeur = excluded.valeur`, cleReglages, string(b)); err != nil {
		t.Fatal(err)
	}
	if err := alertes.Incrementer(ctx, db, "notif"); err != nil {
		t.Fatal(err)
	}
}

func chiffre(t *testing.T, usage, v string) string {
	t.Helper()
	x, err := secrets.Chiffrer(cleTest, usage, v)
	if err != nil {
		t.Fatal(err)
	}
	return x
}

// reglagesPushoverSansSecret : Olvid actif (connexion gRPC) + webhook
// Pushover actif sans secret, accepté par l'ancienne validation et refusé
// par la fabrication.
func reglagesPushoverSansSecret(t *testing.T) Reglages {
	r := ReglagesDefaut()
	r.Canaux.Olvid = &Olvid{Actif: true, Adresse: "127.0.0.1:1", Cle: chiffre(t, usageOlvid, "cle-client")}
	r.Canaux.Webhook = &Webhook{Actif: true, Format: FormatPushover,
		URL: chiffre(t, usageWebhookURL, "https://api.pushover.net/1/messages.json")}
	return r
}

// Points 1 et 2 : un canal invalide ne bloque plus le démarrage ; les
// rechargements ne laissent aucune connexion ouverte.
func TestRevue181CanalInvalideSansFuite(t *testing.T) {
	ctx := context.Background()
	db := baseTest(t)
	ecrireBrut(t, db, reglagesPushoverSansSecret(t))
	j := &journalTest{}
	horloge := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	p, err := NouveauPostier(ctx, OptionsPostier{DB: db, Cle: cleTest, Journal: slog.New(j),
		Maintenant: func() time.Time { return horloge }, DerniereEvaluationOK: time.Now})
	if err != nil {
		t.Fatalf("le serveur doit démarrer sans le canal invalide : %v", err)
	}
	// Le canal invalide est écarté et visible ; les autres sont là.
	etat, _, _ := p.Etat()
	vus := map[string]EtatCanal{}
	for _, e := range etat {
		vus[e.Nom] = e
	}
	if w := vus[NomWebhook]; !w.EnPanne || !strings.Contains(w.Erreur, "réglage invalide") || !strings.Contains(w.Erreur, "Pushover") {
		t.Errorf("webhook : %+v", w)
	}
	if o, ok := vus[NomOlvid]; !ok || o.EnPanne {
		t.Errorf("olvid : %+v (doit marcher malgré le webhook)", o)
	}
	if n := j.compter("écarté"); n != 1 {
		t.Errorf("journal « canal écarté » : %d fois, 1 attendue", n)
	}
	// Signalé aussi par le chemin des pannes (mode ombre : historique).
	var nb int
	_ = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM envois WHERE type = 'panne_canal'`).Scan(&nb)
	if nb != 1 {
		t.Errorf("panne du canal notée %d fois, 1 attendue", nb)
	}
	// Lecture des réglages : pas bloquée par le canal invalide.
	if _, err := LireReglages(ctx, db); err != nil {
		t.Errorf("LireReglages : %v", err)
	}

	// Rechargements : sans changement, rien n'est refait ; avec changement,
	// les anciennes connexions sont fermées. Goroutines stables.
	runtime.GC()
	avant := runtime.NumGoroutine()
	for i := range 300 {
		p.recharger(ctx)
		if i%3 == 0 {
			if err := alertes.Incrementer(ctx, db, "notif"); err != nil {
				t.Fatal(err)
			}
		}
	}
	apres := runtime.NumGoroutine()
	for range 100 {
		if apres <= avant+5 {
			break
		}
		time.Sleep(20 * time.Millisecond) // fermeture gRPC asynchrone
		apres = runtime.NumGoroutine()
	}
	if apres > avant+5 {
		t.Errorf("goroutines : %d avant, %d après 300 rechargements (fuite)", avant, apres)
	}
	if n := j.compter("écarté"); n != 1 {
		t.Errorf("journal « canal écarté » : %d fois après rechargements, 1 attendue", n)
	}
}

// canalFermable : canal simulé qui compte ses fermetures et peut bloquer
// pendant un envoi.
type canalFermable struct {
	nom     string
	fermes  atomic.Int32
	bloquer chan struct{} // nil : pas de blocage
	debut   chan struct{}
	envois  atomic.Int32
}

func (c *canalFermable) Nom() string { return c.nom }
func (c *canalFermable) Envoyer(context.Context, *Message, Mise) error {
	if c.fermes.Load() > 0 {
		return errors.New("connexion déjà fermée (doublon possible)")
	}
	if c.bloquer != nil {
		c.debut <- struct{}{}
		<-c.bloquer
	}
	if c.fermes.Load() > 0 {
		return errors.New("connexion fermée pendant l'envoi")
	}
	c.envois.Add(1)
	return nil
}
func (c *canalFermable) Verifier(context.Context) error { return nil }
func (c *canalFermable) Fermer()                        { c.fermes.Add(1) }

// Point 1 : échec d'ensemble de la fabrique : canaux faits fermés, journal
// une fois, essais espacés.
func TestRevue181EchecFabriqueEspace(t *testing.T) {
	ctx := context.Background()
	db := baseTest(t)
	horloge := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	var faits []*canalFermable
	echouer := atomic.Bool{}
	j := &journalTest{}
	p, err := NouveauPostier(ctx, OptionsPostier{DB: db, Cle: cleTest, Journal: slog.New(j), DerniereEvaluationOK: time.Now,
		Maintenant: func() time.Time { mu.Lock(); defer mu.Unlock(); return horloge },
		Fabrique: func(*Canaux, []byte) (map[string]Canal, error) {
			c := &canalFermable{nom: NomOlvid}
			mu.Lock()
			faits = append(faits, c)
			mu.Unlock()
			if echouer.Load() {
				return map[string]Canal{NomOlvid: c}, errors.New("base illisible")
			}
			return map[string]Canal{NomOlvid: c}, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	echouer.Store(true)
	if err := alertes.Incrementer(ctx, db, "notif"); err != nil {
		t.Fatal(err)
	}
	for range 50 {
		p.Tour(ctx)
	}
	mu.Lock()
	n := len(faits)
	mu.Unlock()
	if n != 2 {
		t.Fatalf("fabrique appelée %d fois, 2 attendues (départ + un essai, puis attente)", n)
	}
	if faits[1].fermes.Load() != 1 {
		t.Error("canal fait pendant l'échec : pas fermé")
	}
	if faits[0].fermes.Load() != 0 {
		t.Error("le canal en place a été fermé alors que l'échec le garde")
	}
	if c := j.compter("réglages illisibles"); c != 1 {
		t.Errorf("erreur journalisée %d fois, 1 attendue", c)
	}
	// Délai écoulé : nouvel essai, sans nouveau message.
	mu.Lock()
	horloge = horloge.Add(6 * time.Second)
	mu.Unlock()
	p.Tour(ctx)
	mu.Lock()
	n = len(faits)
	mu.Unlock()
	if n != 3 || j.compter("réglages illisibles") != 1 {
		t.Errorf("après le délai : %d fabrications, %d messages", n, j.compter("réglages illisibles"))
	}
	// Réparé : canaux refaits, l'ancien fermé.
	echouer.Store(false)
	if err := alertes.Incrementer(ctx, db, "notif"); err != nil {
		t.Fatal(err)
	}
	p.Tour(ctx)
	if faits[0].fermes.Load() != 1 {
		t.Error("ancien canal pas fermé après le rechargement réussi")
	}
}

// Point 3 : le canal est lu sous verrou, et un canal remplacé n'est fermé
// qu'à la fin de son envoi. À lancer avec -race.
func TestRevue181FermetureApresEnvoi(t *testing.T) {
	ctx := context.Background()
	db := baseTest(t)
	r := ReglagesDefaut()
	r.Mode = Actif
	r.Canaux.Principal = NomOlvid
	r.Canaux.Olvid = &Olvid{Actif: true, Adresse: "mirador-olvid:50051", Cle: "cle", Discussion: 7}
	if err := EcrireReglages(ctx, db, r, cleTest, "test", time.Now()); err != nil {
		t.Fatal(err)
	}
	premier := &canalFermable{nom: NomOlvid, bloquer: make(chan struct{}), debut: make(chan struct{})}
	var n atomic.Int32
	p, err := NouveauPostier(ctx, OptionsPostier{DB: db, Cle: cleTest, DerniereEvaluationOK: time.Now,
		Fabrique: func(*Canaux, []byte) (map[string]Canal, error) {
			if n.Add(1) == 1 {
				return map[string]Canal{NomOlvid: premier}, nil
			}
			return map[string]Canal{NomOlvid: &canalFermable{nom: NomOlvid}}, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	fin := make(chan bool)
	go func() {
		fin <- p.envoyerA(ctx, NomOlvid, &Message{Le: time.Now(), Groupe: "x", Gravite: alertes.Critique, Systeme: "test"})
	}()
	<-premier.debut
	// Réglages changés pendant l'envoi : le canal est remplacé…
	if err := alertes.Incrementer(ctx, db, "notif"); err != nil {
		t.Fatal(err)
	}
	p.recharger(ctx)
	if premier.fermes.Load() != 0 {
		t.Fatal("canal fermé en plein envoi")
	}
	// … et fermé une fois l'envoi fini.
	close(premier.bloquer)
	if !<-fin {
		t.Error("envoi en échec : le canal a été fermé pendant l'envoi")
	}
	if premier.fermes.Load() != 1 {
		t.Errorf("canal remplacé fermé %d fois, 1 attendue", premier.fermes.Load())
	}
}

// Point 3 : envois, vérifications et rechargements en parallèle (course
// signalée par -race avant la correction, entre Prevenir et envoyer).
func TestRevue181CourseRecharge(t *testing.T) {
	ctx := context.Background()
	db := baseTest(t)
	r := ReglagesDefaut()
	r.Mode = Actif
	r.Canaux.Telegram = &Telegram{Actif: true, Jeton: jetonTest, Chat: "-1001234"}
	if err := EcrireReglages(ctx, db, r, cleTest, "test", time.Now()); err != nil {
		t.Fatal(err)
	}
	p, err := NouveauPostier(ctx, OptionsPostier{DB: db, Cle: cleTest, DerniereEvaluationOK: time.Now,
		Fabrique: func(*Canaux, []byte) (map[string]Canal, error) {
			return map[string]Canal{NomTelegram: &canalSimule{nom: NomTelegram}}, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range 4 {
		wg.Go(func() {
			for k := range 30 {
				switch (i + k) % 3 {
				case 0:
					p.Prevenir(ctx, "securite", "essai")
				case 1:
					p.envoyer(ctx, &Message{Le: time.Now(), Groupe: "g", Gravite: alertes.Critique, Systeme: "x"}, false)
				default:
					_ = alertes.Incrementer(ctx, db, "notif")
					p.recharger(ctx)
				}
			}
		})
	}
	wg.Wait()
}

// Point 2 (a) : la validation et la fabrication disent la même chose.
func TestRevue181ValiderCommeFabriquer(t *testing.T) {
	pushover := "https://api.pushover.net/1/messages.json"
	cas := []struct {
		nom    string
		canaux func() Canaux
		bon    bool
	}{
		{"pushover actif sans secret", func() Canaux {
			c := CanauxDefaut()
			c.Webhook = &Webhook{Actif: true, Format: FormatPushover, URL: pushover}
			return c
		}, false},
		{"pushover actif avec secret", func() Canaux {
			c := CanauxDefaut()
			c.Webhook = &Webhook{Actif: true, Format: FormatPushover, URL: pushover,
				Secret: strings.Repeat("a", 30) + ":" + strings.Repeat("b", 30)}
			return c
		}, true},
		{"olvid adresse publique", func() Canaux {
			c := CanauxDefaut()
			c.Olvid = &Olvid{Actif: true, Adresse: "8.8.8.8:50051", Cle: "k"}
			return c
		}, false},
		{"olvid nom avec point", func() Canaux {
			c := CanauxDefaut()
			c.Olvid = &Olvid{Actif: true, Adresse: "olvid.exemple.fr:50051", Cle: "k"}
			return c
		}, false},
		{"olvid nom de conteneur", func() Canaux {
			c := CanauxDefaut()
			c.Olvid = &Olvid{Actif: true, Adresse: "mirador-olvid:50051", Cle: "k"}
			return c
		}, true},
		{"olvid adresse docker", func() Canaux {
			c := CanauxDefaut()
			c.Olvid = &Olvid{Actif: true, Adresse: "172.30.0.21:50051", Cle: "k"}
			return c
		}, true},
		{"email expéditeur invalide", func() Canaux {
			c := CanauxDefaut()
			c.Email = &Email{Actif: true, Serveur: "smtp.exemple.fr:587", Securite: "starttls", De: "pas une adresse", A: []string{"a@exemple.fr"}}
			return c
		}, false},
		{"telegram bon", func() Canaux {
			c := CanauxDefaut()
			c.Telegram = &Telegram{Actif: true, Jeton: jetonTest, Chat: "-1001234"}
			return c
		}, true},
	}
	for _, x := range cas {
		c, err := PreparerSecrets(x.canaux(), Canaux{}, cleTest)
		if err != nil {
			t.Fatalf("%s : %v", x.nom, err)
		}
		errV := c.Valider(false)
		canaux, errF := fabriquer(&c, cleTest)
		for _, k := range canaux {
			fermerCanal(k)
		}
		if (errV == nil) != x.bon || (errF == nil) != x.bon {
			t.Errorf("%s : valider %v, fabriquer %v (bon attendu : %v)", x.nom, errV, errF, x.bon)
		}
	}
}

// Point 5 : adresses du daemon Olvid.
func TestRevue181AdresseOlvid(t *testing.T) {
	for a, ok := range map[string]bool{
		"mirador-olvid:50051": true, "172.30.0.21:50051": true, "127.0.0.1:50051": true, "[::1]:50051": true,
		"192.168.1.5:50051": true, "[fd00::5]:50051": true, "localhost:50051": true,
		"8.8.8.8:50051": false, "olvid.exemple.fr:50051": false, "169.254.169.254:80": false,
		"[2001:db8::1]:50051": false, "mirador-olvid": false, "mirador-olvid:0": false, ":50051": false,
		"[fe80::1%eth0]:50051": false, "100.64.0.1:50051": false,
	} {
		if err := VerifierAdresseOlvid(a); (err == nil) != ok {
			t.Errorf("%s : %v (accepté attendu : %v)", a, err, ok)
		}
	}
	// À la connexion : un nom qui mène à une adresse publique est refusé.
	refus := func(ip string) bool { return !adresseOlvidPermise(net.ParseIP(ip)) }
	if !refus("8.8.8.8") || !refus("169.254.169.254") || refus("172.18.0.2") || refus("127.0.0.1") {
		t.Error("contrôle des adresses jointes")
	}
}
