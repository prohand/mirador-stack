// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"slices"
	"strings"
	"time"

	"mirador-stack/internal/server/base"
	"mirador-stack/internal/server/dnspublic"
	"mirador-stack/internal/server/domaines"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/heuresure"
	"mirador-stack/internal/server/messagerie"
	"mirador-stack/internal/server/transparence"
)

// Listes noires (SPEC § 372) et messagerie (§ 375 à 381) : bases et séries
// écrites pour les alertes.

const (
	maxComptesMail = 50
	gardeFait      = 24 * time.Hour // un fait daté reste en alerte un jour
	rythmeDMARC    = 10 * time.Minute
)

func (s *Serveur) ouvrirMessagerie(cle []byte, journal *slog.Logger) *messagerie.Parc {
	fichier := func(id string) string { return s.chemin("mail-" + id + ".db") }
	return &messagerie.Parc{Reglages: s.db, Cle: cle, Journal: journal.With("composant", "messagerie"),
		Base: func(id string) (*sql.DB, error) { return base.Ouvrir(fichier(id)) },
		Effacer: func(id string) (errs error) {
			for _, suite := range []string{"", "-wal", "-shm"} {
				if err := os.Remove(fichier(id) + suite); err != nil && !errors.Is(err, fs.ErrNotExist) {
					errs = errors.Join(errs, err)
				}
			}
			return errs
		},
		Publiee: func(ctx context.Context, depot string) (string, error) {
			tag, err := flotte.DernierTagGitHub(ctx, flotte.SourceGitHub{}, depot)
			return strings.TrimPrefix(tag, "v"), err
		}, ApresRefus: s.apresRefusMail}
}

// clesMail : domaines des serveurs de messagerie et leur clé DKIM (SPEC § 373).
func (s *Serveur) clesMail(context.Context) map[string]dnspublic.Cle {
	out := map[string]dnspublic.Cle{}
	for d, k := range s.mail.ClesDKIM() {
		out[d] = dnspublic.Cle(k)
	}
	return out
}

// nomsServeursMail : noms des serveurs réglés dans Messagerie (SPEC § 475).
func (s *Serveur) nomsServeursMail(ctx context.Context) (out []string) {
	if s.mail.Eteint() {
		return nil
	}
	l, err := messagerie.LireReglages(ctx, s.db)
	if err != nil {
		s.journal.Warn("serveurs de messagerie", "erreur", err)
	}
	for _, r := range l {
		if n := r.Hote(); n != "" && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}

// adressesEnvoi : celles des rapports DMARC de la semaine qui sont à vous. Un
// rapport peut être faux : une adresse inconnue n'est jamais interrogée.
func (s *Serveur) adressesEnvoi(ctx context.Context) []string {
	if s.rapports == nil || s.console == nil || s.mail.Eteint() {
		return nil
	}
	l, err := s.rapports.Expediteurs(ctx, heuresure.Maintenant().Add(-7*24*time.Hour), s.console.AdressesAVous(ctx))
	if err != nil {
		s.journal.Warn("rapports DMARC", "erreur", err)
	}
	return l
}

// domainesPrincipaux : domaines écrits sur la page Domaines et ceux des
// serveurs de messagerie, sans sous-domaine.
func (s *Serveur) domainesPrincipaux(ctx context.Context) (out []string, err error) {
	l, _, err := s.dns.Domaines(ctx)
	for _, d := range l {
		if p := domaines.Principal(d); p != "" && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out, err
}

// nomsConnus : sous-domaines des sondes et des certificats publics, pour
// surveiller leur adresse (SPEC § 470).
func (s *Serveur) nomsConnus(ctx context.Context) (n dnspublic.Noms, err error) {
	ss, err := flotte.LireSondes(ctx, s.db)
	if err != nil {
		return n, err
	}
	n.Sondes = domaines.Hotes(ss)
	if s.console == nil || !s.console.CertificatsActifs() {
		return n, nil
	}
	m, err := transparence.Lire(ctx, s.db)
	for _, x := range m {
		n.Certificats = append(n.Certificats, x.Noms...)
	}
	return n, err
}

func (i *interne) ajoutsMail(ctx context.Context, t time.Time, ajout func(nom string, v float64, etq ...string)) {
	s := i.s
	r, err := dnspublic.Lire(ctx, s.db)
	if err != nil {
		s.journal.Warn("listes noires", "erreur", err)
		err = nil
	}
	for a, x := range r.Adresses {
		if n := len(x.Listes); n > 0 {
			ajout(dnspublic.Metrique, float64(n), "adresse", a)
		}
	}
	for nom, x := range r.Serveurs {
		for a, p := range x.Adresses {
			if p.Etat == dnspublic.Erreur || p.Etat == dnspublic.Attention {
				ajout(dnspublic.MetriqueInverse, 1, "serveur", nom, "adresse", a)
			}
		}
		for port, c := range x.Ports {
			if c.Bientot(t) {
				ajout(dnspublic.MetriqueCertificat, float64(c.Jours(t)), "serveur", nom, "port", port)
			}
		}
	}
	for a, p := range r.Envoi {
		if p.Etat == dnspublic.Erreur || p.Etat == dnspublic.Attention {
			ajout(dnspublic.MetriqueInverse, 1, "serveur", r.Principal(), "adresse", a)
		}
	}
	siennes := func(string) bool { return false }
	if s.console != nil {
		siennes, err = s.console.AdressesSiennes(ctx)
	}
	if err != nil { // mieux vaut une alerte de trop
		s.journal.Warn("adresses de vos machines", "erreur", err)
	}
	for d, x := range r.Domaines {
		for _, c := range x.Changements {
			switch {
			case t.Sub(time.Unix(c.Le, 0)) >= gardeFait:
			case c.Quoi == dnspublic.QuoiAdresse: // autre règle, sauf vers une de vos machines (SPEC § 470)
				if len(c.Inconnues(siennes)) > 0 {
					ajout("mirador_domaine_adresse_change", 1, "domaine", d)
				}
			case c.Quoi == "NS": // autre règle : le domaine entier peut être volé (SPEC § 394)
				ajout("mirador_domaine_ns_change", 1, "domaine", d)
			default:
				ajout("mirador_mail_dns_change", 1, "domaine", d, "quoi", c.Quoi)
			}
		}
	}
	certs, err := transparence.Lire(ctx, s.db)
	if err != nil {
		s.journal.Warn("certificats publics", "erreur", err)
	}
	for d, x := range certs {
		for _, c := range x.Nouveaux {
			if c.Grave() && t.Sub(time.Unix(c.Vu, 0)) < gardeFait {
				ajout(transparence.Metrique, 1, "domaine", d, "autorite", c.Autorite)
			}
		}
	}
	if s.mail == nil {
		return // tests
	}
	for d, n := range i.echecsDMARC(ctx, t) {
		ajout("mirador_mail_dmarc_echecs", float64(n), "domaine", d)
	}
	for _, x := range s.mail.Liste() {
		s.ajoutsServeurMail(ctx, t, x, ajout)
	}
}

func (s *Serveur) ajoutsServeurMail(ctx context.Context, t time.Time, m *messagerie.Suivi, ajout func(nom string, v float64, etq ...string)) {
	e := m.Etat()
	if e.Essai.IsZero() {
		return // pas encore lu
	}
	nom := e.Nom
	chiffresServeurMail(e, ajout)
	// Ce qui est déjà lu compte même si le serveur ne répond plus.
	envois, err := m.Envois(ctx, t.Add(-time.Hour), maxComptesMail)
	pics, err2 := m.Pics(ctx, t)
	vols, err3 := m.Suspects(ctx, t.Add(-gardeFait))
	transferts, err4 := m.Transferts(ctx, t.Add(-gardeFait), true)
	attaque, err5 := m.Attaque(ctx, t)
	if err := errors.Join(err, err2, err3, err4, err5); err != nil {
		s.journal.Warn("messagerie : alertes", "erreur", err)
	}
	if attaque > 0 {
		ajout("mirador_mail_attaque", float64(attaque), "serveur", nom)
	}
	for _, x := range envois {
		ajout("mirador_mail_envoyes_heure", float64(max(x.N, x.Dest)), "compte", x.Compte, "serveur", nom)
	}
	for _, x := range pics[:min(len(pics), maxComptesMail)] {
		ajout("mirador_mail_pic", float64(x.N), "compte", x.Compte, "serveur", nom)
	}
	for _, x := range vols[:min(len(vols), maxComptesMail)] {
		ajout("mirador_mail_suspect", float64(x.Essais), "compte", x.Compte, "adresse", x.IP, "serveur", nom)
	}
	for _, x := range transferts[:min(len(transferts), maxComptesMail)] {
		ajout("mirador_mail_transfert", 1, "compte", x.Compte, "vers", x.Vers, "serveur", nom)
	}
}

// echecsDMARC : gardé dix minutes (les rapports arrivent une fois par jour).
type echecsDMARC struct {
	le time.Time
	l  map[string]int
}

func (i *interne) echecsDMARC(ctx context.Context, t time.Time) map[string]int {
	s := i.s
	if s.rapports == nil || s.console == nil || t.Sub(i.dmarc.le) < rythmeDMARC {
		return i.dmarc.l
	}
	vide, err := s.rapports.Vide(ctx)
	var l map[string]int
	if err == nil && !vide {
		l, err = s.rapports.RatesDeVosServeurs(ctx, t, s.console.AdressesAVous(ctx))
	}
	if err != nil {
		s.journal.Warn("rapports DMARC", "erreur", err)
	}
	i.dmarc = echecsDMARC{t, l}
	return l
}

// chiffresServeurMail : ce que dit la dernière lecture.
func chiffresServeurMail(e messagerie.Etat, ajout func(nom string, v float64, etq ...string)) {
	nom := e.Nom
	joignable := 1.0
	if e.Erreur != "" {
		joignable = 0
	}
	ajout("mirador_mail_joignable", joignable, "serveur", nom)
	c := e.Chiffres()
	if c == nil {
		return // jamais lu
	}
	ajout("mirador_mail_file_differes", float64(c.Differes), "serveur", nom)
	for _, b := range c.Boites {
		ajout("mirador_mail_boite_ratio", float64(b.Pourcent)/100, "boite", b.Adresse, "serveur", nom)
	}
}
