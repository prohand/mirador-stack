// SPDX-License-Identifier: GPL-3.0-or-later

package notif

import (
	"context"
	"testing"
	"time"

	"mirador-stack/internal/server/alertes"
)

// Revue du 22/12 (SPEC § 285).

// relancer : nouveau démarrage du serveur, même base et mêmes alertes.
func (b *banc) relancer() {
	b.t.Helper()
	g, err := Nouveau(context.Background(), Options{DB: b.db, Envoyeur: b.env,
		EnCours: func() []alertes.Alerte { return b.actives }, Maintenant: func() time.Time { return b.horloge }})
	if err != nil {
		b.t.Fatal(err)
	}
	b.g = g
}

// envoye : message noté dans l'historique (le banc n'a pas de postier).
func (b *banc) envoye(m *Message) {
	b.t.Helper()
	if err := NoterEnvoi(context.Background(), b.db, Envoi{Le: m.Le, Canal: NomTelegram, Groupe: m.Groupe, Gravite: m.Gravite,
		Type: m.Type, Nb: m.Nb(), Statut: "ok"}); err != nil {
		b.t.Fatal(err)
	}
}

// Redémarrage pendant la panne d'un site : pas de second « Site
// injoignable », et le retour est annoncé, en un seul message.
func TestRedemarrageSiteInjoignable(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesSite(time.Minute, "pve", "maison", "nas", "maison")
	pve := alerte(1, "AgentMuet", alertes.Critique, "pve", b.horloge)
	nas := alerte(2, "AgentMuet", alertes.Critique, "nas", b.horloge)
	b.debut(pve)
	b.debut(nas)
	b.avancer(5 * time.Second)
	m := b.avancer(15 * time.Second)
	if len(m) != 1 || m[0].Site != "maison" {
		t.Fatalf("message du site : %+v", m)
	}
	b.envoye(m[0])
	b.horloge = b.horloge.Add(10 * time.Minute)
	b.relancer()
	for range 20 {
		if m := b.avancer(30 * time.Second); len(m) != 0 {
			t.Fatalf("après le redémarrage : %+v", m[0])
		}
	}
	// Le site revient, le serveur redémarre avant l'envoi du retour.
	b.fin(pve)
	b.fin(nas)
	for _, a := range []alertes.Alerte{pve, nas} {
		if _, err := b.db.Exec(`INSERT INTO alertes(id, regle, etiquettes, gravite, etat, debut, active_le, fin) VALUES (?, 'AgentMuet', ?, 'critical', 'resolue', ?, ?, ?)`,
			a.ID, `{"alertname":"AgentMuet","severity":"critical","instance":"`+a.Machine()+`"}`, a.Debut.UnixMilli(), a.ActiveLe.UnixMilli(), b.horloge.UnixMilli()); err != nil {
			t.Fatal(err)
		}
	}
	b.relancer()
	m = nil
	for range 40 {
		m = append(m, b.avancer(30*time.Second)...)
	}
	if len(m) != 1 || m[0].Type != TypeResolution || m[0].Site != "maison" || len(m[0].Resolues) != 2 {
		t.Fatalf("retour du site après un redémarrage : %d message(s) %+v", len(m), m)
	}
}

// Escalade déjà envoyée : pas renvoyée à chaque redémarrage ; pas encore
// envoyée : elle part.
func TestRedemarrageEscalade(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	r, _ := LireReglages(ctx, b.db)
	ro := r.Routes[alertes.Critique]
	ro.Escalade = alertes.Duree(15 * time.Minute)
	r.Routes[alertes.Critique] = ro
	if err := EcrireReglages(ctx, b.db, r, cleTest, "test", b.horloge); err != nil {
		t.Fatal(err)
	}
	b.debut(alerte(7, "CpuEleve", alertes.Critique, "pc1", b.horloge))
	for _, x := range b.avancer(time.Minute) {
		b.envoye(x)
	}
	b.relancer()
	m := b.avancer(15 * time.Minute)
	if len(m) != 1 || !m[0].Escalade {
		t.Fatalf("escalade perdue au redémarrage : %+v", m)
	}
	b.envoye(m[0])
	for range 3 {
		b.relancer()
		for _, x := range b.avancer(time.Minute) {
			if x.Escalade {
				t.Fatal("escalade renvoyée après un redémarrage")
			}
		}
	}
}

// Infos gardées pour le condensé : ni rappel ni fin un par un après un
// redémarrage.
func TestRedemarrageCondense(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	r, _ := LireReglages(ctx, b.db)
	r.Condense = &Condense{Actif: true, Heure: "08:00"}
	if err := EcrireReglages(ctx, b.db, r, cleTest, "test", b.horloge); err != nil {
		t.Fatal(err)
	}
	info := alerte(1, "MiseAJourDisponible", alertes.Info, "web", b.horloge)
	b.debut(info)
	b.horloge = b.horloge.Add(time.Hour)
	b.relancer()
	for range 48 {
		for _, m := range b.avancer(30 * time.Minute) {
			if m.Type != TypeCondense {
				t.Fatalf("info envoyée seule : %+v", m)
			}
		}
	}
	b.fin(info)
	for _, m := range b.avancer(time.Hour) {
		if m.Type != TypeCondense {
			t.Fatalf("fin d'une info envoyée seule : %+v", m)
		}
	}
}

// Canal en panne : une copie vers les téléphones au premier envoi, pas à
// chaque essai de vidage de la file.
func TestCopieUneFoisCanalEnPanne(t *testing.T) {
	ctx := context.Background()
	db := baseTest(t)
	installerServicePush(t)
	t0 := time.Unix(1_800_000_000, 0)
	tel := nouvelAppareilTest(t, "/fcm/send/tel")
	if err := AbonnerPush(ctx, db, compteTest(t, db, "lea", 0), tel.a, "https://mirador.exemple.fr", "Chrome sur Android", t0); err != nil {
		t.Fatal(err)
	}
	r := ReglagesDefaut()
	r.Mode = Actif
	r.Canaux.Telegram = &Telegram{Actif: true, Jeton: jetonTest, Chat: "-1001234"}
	r.Canaux.Application = &Application{Actif: true, Copie: true}
	if err := EcrireReglages(ctx, db, r, cleTest, "test", t0); err != nil {
		t.Fatal(err)
	}
	tg := &canalSimule{nom: NomTelegram}
	tg.panne.Store(true)
	p, err := NouveauPostier(ctx, OptionsPostier{DB: db, Cle: cleTest, DerniereEvaluationOK: time.Now, Maintenant: func() time.Time { return t0 },
		Fabrique: func(*Canaux, []byte) (map[string]Canal, error) { return map[string]Canal{NomTelegram: tg}, nil }})
	if err != nil {
		t.Fatal(err)
	}
	p.Envoyer(ctx, &Message{Le: t0, Groupe: "g3", Gravite: alertes.Critique, Actives: []alertes.Alerte{alerte(3, "AgentMuet", alertes.Critique, "pve1", t0)}, Nouvelles: 1}, nil)
	for range 4 {
		p.viderFile(ctx)
	}
	tg.panne.Store(false)
	p.viderFile(ctx)
	var copies int
	_ = db.QueryRow(`SELECT count(*) FROM envois WHERE canal = ? AND groupe = 'g3'`, NomApplication).Scan(&copies)
	if n := p.TailleFile(ctx); copies != 1 || n != 0 {
		t.Fatalf("%d copie(s), 1 attendue ; file %d", copies, n)
	}
}
