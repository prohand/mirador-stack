// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"time"

	"mirador-stack/internal/server/dnspublic"
)

// Listes noires (SPEC § 372) et messagerie mailcow (§ 375) : séries écrites
// pour les alertes.

const (
	maxComptesMail = 50
	boiteSuivie    = 80 // % : en dessous, pas de série
)

// clesMailcow : domaines de mailcow et leur clé DKIM (SPEC § 373).
func (s *Serveur) clesMailcow(context.Context) map[string]dnspublic.Cle {
	out := map[string]dnspublic.Cle{}
	for d, k := range s.mail.ClesDKIM() {
		out[d] = dnspublic.Cle(k)
	}
	return out
}

func (s *Serveur) ajoutsMail(ctx context.Context, t time.Time, ajout func(nom string, v float64, etq ...string)) {
	r, err := dnspublic.Lire(ctx, s.db)
	if err != nil {
		s.journal.Warn("listes noires", "erreur", err)
	}
	for a, x := range r.Adresses {
		if n := len(x.Listes); n > 0 {
			ajout(dnspublic.Metrique, float64(n), "adresse", a)
		}
	}

	if s.mail == nil {
		return // tests
	}
	e := s.mail.Etat()
	if e.Essai.IsZero() {
		return // pas réglé, ou pas encore lu
	}
	if e.Erreur != "" {
		ajout("mirador_mail_joignable", 0)
		return
	}
	ajout("mirador_mail_joignable", 1)
	ajout("mirador_mail_file_differes", float64(e.NbDiffere))
	for _, b := range e.Boites { // les plus pleines d'abord
		if b.Pourcent < boiteSuivie {
			break
		}
		if b.Active {
			ajout("mirador_mail_boite_ratio", float64(b.Pourcent)/100, "boite", b.Adresse)
		}
	}
	envois, err := s.mail.Envois(ctx, t.Add(-time.Hour), maxComptesMail)
	if err != nil {
		s.journal.Warn("messagerie : envois", "erreur", err)
	}
	for _, x := range envois {
		ajout("mirador_mail_envoyes_heure", float64(max(x.N, x.Dest)), "compte", x.Compte)
	}
}
