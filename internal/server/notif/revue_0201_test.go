// SPDX-License-Identifier: GPL-3.0-or-later

package notif

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/webpush"
)

// Revue du 02/01 (SPEC § 625) : un canal muet ne retarde plus les autres, et
// aucun message n'est perdu ni répété.

// canalMuet : accepte l'envoi et ne répond jamais avant lâcher (ou le délai).
type canalMuet struct {
	canalSimule
	lacher chan struct{}
}

func (c *canalMuet) Envoyer(ctx context.Context, m *Message, o Mise) error {
	select {
	case <-c.lacher:
		return c.canalSimule.Envoyer(ctx, m, o)
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *canalMuet) DelaiEnvoi() time.Duration { return time.Minute }

func messageCritique(n string, machine string) *Message {
	a := alerte(1, n, alertes.Critique, machine, time.Now())
	return &Message{Le: time.Now(), Groupe: n, Gravite: alertes.Critique, Type: TypeAlerte, Actives: []alertes.Alerte{a}, Nouvelles: 1}
}

func attendre(t *testing.T, quoi string, f func() bool) {
	t.Helper()
	for i := 0; i < 500; i++ {
		if f() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("jamais arrivé : %s", quoi)
}

func (c *canalSimule) nombre() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.recus)
}

func postierMuet(t *testing.T, r Reglages) (p *Postier, tg *canalSimule, mail *canalMuet) {
	t.Helper()
	db := baseTest(t)
	ctx, fin := context.WithCancel(context.Background())
	t.Cleanup(fin)
	r.Mode = Actif
	r.Canaux.Telegram = &Telegram{Actif: true, Jeton: jetonTest, Chat: "-1001234"}
	r.Canaux.Email = &Email{Actif: true, Serveur: "mail.example.org:587", Securite: "starttls", De: "mirador@example.org", A: []string{"admin@example.org"}}
	r.Canaux.Secours = NomEmail
	if err := EcrireReglages(ctx, db, r, cleTest, "test", time.Now()); err != nil {
		t.Fatal(err)
	}
	tg, mail = &canalSimule{nom: NomTelegram}, &canalMuet{canalSimule: canalSimule{nom: NomEmail}, lacher: make(chan struct{})}
	p, err := NouveauPostier(ctx, OptionsPostier{DB: db, Cle: cleTest, DerniereEvaluationOK: time.Now,
		Fabrique: func(c *Canaux, _ []byte) (map[string]Canal, error) {
			out := map[string]Canal{}
			if c.Telegram != nil {
				out[NomTelegram] = tg
			}
			if c.Email != nil {
				out[NomEmail] = mail
			}
			return out, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	p.attente = 200 * time.Millisecond
	return p, tg, mail
}

// Mode « tous les canaux » : le mail muet ne retarde ni la première alerte ni
// les suivantes, et reçoit tout, dans l'ordre, à son retour.
func TestCanalMuetNeRetardePas(t *testing.T) {
	r := ReglagesDefaut()
	r.Canaux.Tous = []string{alertes.Critique}
	p, tg, mail := postierMuet(t, r)
	t0 := time.Now()
	for i := range 5 {
		if !p.envoyer(t.Context(), messageCritique(fmt.Sprintf("Panne%d", i), "srv"), true) {
			t.Fatal("message pris par Telegram, mais annoncé comme non envoyé")
		}
		if tg.nombre() != i+1 {
			t.Fatalf("alerte %d pas encore sur Telegram", i+1)
		}
	}
	// Une seule attente, la première : le canal est ensuite connu comme lent.
	if d := time.Since(t0); d > 2*time.Second {
		t.Errorf("5 alertes en %s malgré un seul canal muet", d)
	}
	if n := p.TailleFile(t.Context()); n != 0 {
		t.Errorf("%d messages en file alors que Telegram les a pris", n)
	}
	close(mail.lacher)
	attendre(t, "les 5 alertes par mail", func() bool { return mail.nombre() == 5 })
	for i, x := range mail.vider() {
		if !strings.Contains(x, fmt.Sprintf("Panne%d", i)) {
			t.Errorf("mail %d : ordre perdu : %q", i, x)
		}
	}
}

// Destinataires par site sur un canal muet : même chose.
func TestDestinataireMuetNeRetardePas(t *testing.T) {
	r := ReglagesDefaut()
	for i := range 10 {
		r.Destinataires = append(r.Destinataires, Destinataire{Cible: "site:lyon", Canal: NomEmail, Adresse: fmt.Sprintf("a%d@example.org", i)})
	}
	p, tg, mail := postierMuet(t, r)
	if _, err := p.opt.DB.Exec(`INSERT INTO machines(nom, statut, site, cree_le) VALUES ('web', 'approuvee', 'lyon', 1)`); err != nil {
		t.Fatal(err)
	}
	t0 := time.Now()
	for i := range 4 {
		p.envoyer(t.Context(), messageCritique(fmt.Sprintf("Panne%d", i), "web"), true)
	}
	if d := time.Since(t0); d > 2*time.Second || tg.nombre() != 4 {
		t.Errorf("4 alertes en %s, %d sur Telegram", d, tg.nombre())
	}
	close(mail.lacher)
	attendre(t, "40 copies", func() bool { return mail.nombre() == 40 })
}

// Escalade : le secours n'a pas encore répondu, puis refuse. Le message est
// gardé pour lui, une seule fois.
func TestEscaladeSecoursMuet(t *testing.T) {
	r := ReglagesDefaut()
	r.Canaux.Tous = []string{alertes.Critique}
	p, _, mail := postierMuet(t, r)
	m := messageCritique("Panne", "srv")
	m.Escalade = true
	p.envoyer(t.Context(), m, true)
	if n := p.TailleFile(t.Context()); n != 0 {
		t.Fatalf("%d en file avant la réponse du secours", n)
	}
	mail.panne.Store(true)
	close(mail.lacher)
	attendre(t, "escalade gardée en file", func() bool { return p.TailleFile(t.Context()) == 1 })
}

// File d'un canal bornée : le reste est refusé et noté.
func TestFileAPartBornee(t *testing.T) {
	var l filesAPart
	stop := make(chan struct{})
	l.ajouter("x", func() { <-stop })
	attendre(t, "premier envoi commencé", func() bool { l.mu.Lock(); defer l.mu.Unlock(); return len(l.files["x"]) == 0 })
	var mu sync.Mutex
	faits := 0
	for range MaxAPart {
		if !l.ajouter("x", func() { mu.Lock(); faits++; mu.Unlock() }) {
			t.Fatal("refusé trop tôt")
		}
	}
	if l.ajouter("x", func() {}) {
		t.Error("file sans limite")
	}
	if !l.ajouter("y", func() {}) {
		t.Error("un autre canal est bloqué")
	}
	close(stop)
	attendre(t, "file vidée", func() bool { return !l.occupee("x") })
	if faits != MaxAPart {
		t.Errorf("%d envois faits sur %d", faits, MaxAPart)
	}
}

// Le délai de celui qui prévient finit pendant l'attente d'un canal muet : le
// message est gardé en file et noté.
func TestDelaiFiniMessageGarde(t *testing.T) {
	p, tg, _ := postierMuet(t, ReglagesDefaut())
	tg.panne.Store(true)
	ctx, fin := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer fin()
	p.Prevenir(ctx, "securite=x", "Compte verrouillé")
	if n := p.TailleFile(t.Context()); n != 1 {
		t.Errorf("%d message en file, 1 attendu", n)
	}
	var n int
	if err := p.opt.DB.QueryRow(`SELECT COUNT(*) FROM envois WHERE statut = 'echec'`).Scan(&n); err != nil || n != 2 {
		t.Errorf("%d essais notés (%v), 2 attendus", n, err)
	}
}

// Base qui refuse d'écrire (disque plein) : un message de la file, ou un test
// de canal, ne part qu'une fois.
func TestFileSansDoublonBaseEnLecture(t *testing.T) {
	ctx := t.Context()
	p, tg, mail := postierMuet(t, ReglagesDefaut())
	close(mail.lacher)
	p.mettreEnFile(ctx, messageCritique("Panne", "srv"))
	if _, err := p.opt.DB.Exec(`INSERT INTO tests_canaux(canal, demande_le) VALUES ('telegram', 1)`); err != nil {
		t.Fatal(err)
	}
	p.opt.DB.SetMaxOpenConns(1)
	if _, err := p.opt.DB.Exec(`PRAGMA query_only = 1`); err != nil {
		t.Fatal(err)
	}
	for range 5 {
		p.viderFile(ctx)
		p.faireTests(ctx)
	}
	if n := tg.nombre(); n != 2 {
		t.Errorf("%d messages envoyés, 2 attendus (un de la file, un test)", n)
	}
	if _, err := p.opt.DB.Exec(`PRAGMA query_only = 0`); err != nil {
		t.Fatal(err)
	}
	p.viderFile(ctx)
	p.faireTests(ctx)
	var faits int
	_ = p.opt.DB.QueryRow(`SELECT COUNT(*) FROM tests_canaux WHERE statut = 'ok'`).Scan(&faits)
	if n := p.TailleFile(ctx); n != 0 || faits != 1 || tg.nombre() != 2 || len(p.testsFaits) != 0 {
		t.Errorf("après le retour : %d en file, %d test noté, %d envoyés", n, faits, tg.nombre())
	}
}

// Aucun texte venu d'une machine ne garde de mise en forme active, où qu'il
// soit dans le message.
func TestToutEstNeutre(t *testing.T) {
	const mal = "[ici](https://faux.example/) ```"
	a := alerte(1, "CpuEleve", alertes.Critique, "pc", time.Now())
	a.Resume, a.Description, a.AcquitteePar = mal, mal, "web:"+mal
	cle := cleAlerte(a.Etiquettes)
	m := &Message{Le: time.Now(), Groupe: "g", Gravite: alertes.Critique, Type: TypeAlerte, Nouvelles: 1, Actives: []alertes.Alerte{a}, Resolues: []alertes.Alerte{a},
		Changements: map[string]string{cle: mal}, Raisons: map[string]string{cle: mal}, Extraits: map[string][]string{cle: {mal}},
		Causes: map[string]Cause{cle: {Texte: mal, Ligne: mal}}}
	// Entre deux « ``` » de Mirador (les logs), un lien ne s'active pas.
	var s string
	for i, morceau := range strings.Split(Texte(m, Mise{BlocCode: true}), "```\n") {
		if i%2 == 0 {
			s += morceau
		}
	}
	if strings.Contains(s, "](") || strings.Contains(s, "```") {
		t.Errorf("mise en forme active : %q", s)
	}
}

// Un texte plein de « < » passe par le push, raccourci s'il le faut.
func TestPushToujoursAssezCourt(t *testing.T) {
	for _, signe := range []string{"<", "\"", "\\", "é", "🧪", "\x01", "a"} {
		a := alerte(1, "X", alertes.Critique, "pc", time.Now())
		a.Resume = strings.Repeat(signe, 700)
		m := &Message{Le: time.Now(), Gravite: alertes.Critique, Type: TypeAlerte, Nouvelles: 1, Actives: []alertes.Alerte{a}}
		b, err := chargeDe(m, Mise{}, 1).octets()
		var c ChargePush
		if err != nil || len(b) > webpush.TailleMaxMessage || json.Unmarshal(b, &c) != nil || c.Corps == "" {
			t.Errorf("%q : %d octets (%v)", signe, len(b), err)
		}
		if signe == "<" && strings.Contains(string(b), `\u003c`) {
			t.Error("« < » écrit sur six signes")
		}
	}
}

var errTest = errors.New("refusé")

// essayerUn : un refus compte pour l'état du canal seulement si demandé.
func TestCompterDansEssayerUn(t *testing.T) {
	p, tg, _ := postierMuet(t, ReglagesDefaut())
	tg.panne.Store(true)
	for range 2 {
		_, err := p.essayerUn(t.Context(), NomTelegram, messageCritique("X", "srv"), p.reglages, time.UTC, false, "", false)
		if err == nil {
			t.Fatal(errTest)
		}
	}
	if e := p.etats[NomTelegram]; e.echecs != 0 {
		t.Errorf("%d échecs comptés", e.echecs)
	}
}
