// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"cmp"
	"context"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/stockage/journaux"
)

// Page d'une alerte : lien vers les lignes de log qui l'ont déclenchée
// (SPEC § 425).

// logsAlerte : le bouton. Lien vide : aucune ligne gardée (Absentes).
type logsAlerte struct {
	Texte, Lien string
	Absentes    bool
}

const (
	logsAvantAlerte    = time.Hour              // les règles comptent l'heure écoulée
	logsApresAlerte    = 24 * time.Hour         // au-delà, ce n'est plus ce qui l'a déclenchée
	attenteLogsAlerte  = 700 * time.Millisecond // la page n'attend pas plus
	conteneurAutourMin = 15 * time.Minute
)

// logsDeLAlerte : nil si l'alerte ne vient pas d'un journal. conteneur : nom
// du conteneur dont elle parle.
func (c *Console) logsDeLAlerte(ctx context.Context, a *alertes.Alerte, conteneur string, t time.Time) *logsAlerte {
	if c.opt.Logs == nil || a.Debut.IsZero() {
		return nil
	}
	if !a.Fin.IsZero() {
		t = a.Fin
	}
	fin := func(apres time.Duration) time.Time {
		if x := a.Debut.Add(apres); x.Before(t) {
			return x
		}
		return t
	}
	v := url.Values{}
	if m := a.Machine(); m != "" {
		v.Set("host", m)
	}
	texte := "Logs qui ont déclenché l'alerte"
	de, au := a.Debut.Add(-logsAvantAlerte), fin(logsApresAlerte)
	ip, errIP := netip.ParseAddr(a.Etiquettes.Get("adresse"))
	switch {
	case strings.HasPrefix(a.Regle, "AlerteLogs"):
		// Alerte écrite depuis la page Logs : sa propre recherche.
		requete, minutes := c.rechercheDeLAlerte(ctx, a.Etiquettes.Get("nom"))
		if requete == nil {
			return nil // supprimée ou renommée depuis
		}
		if m := v.Get("host"); m != "" {
			requete.Set("host", m)
		}
		v, de = requete, a.Debut.Add(-time.Duration(minutes+2)*time.Minute)
	case errIP == nil && regleDeJournal(a.Regle):
		v.Set("q", `"`+ip.WithZone("").String()+`"`)
	case a.Regle == "SshAttaque" || a.Regle == "SshAttaqueLente":
		// « preauth » : mot écrit par sshd à la fin de chaque connexion coupée
		// avant d'avoir réussi (SPEC § 521).
		if v.Get("host") == "" {
			return nil
		}
		texte = "Connexions SSH ratées dans les logs"
		v.Set("q", "preauth")
		if a.Regle == "SshAttaqueLente" { // comptée par jour, en UTC
			de = a.Debut.UTC().Truncate(24 * time.Hour)
		}
	case conteneur != "" && v.Get("host") != "":
		texte = "Logs du conteneur à ce moment"
		v.Set("container", conteneur)
		de, au = a.Debut.Add(-conteneurAutourMin), fin(time.Hour)
	default:
		return nil
	}
	v.Set("de", strconv.FormatInt(de.UnixMilli(), 10))
	v.Set("a", strconv.FormatInt(max(au.UnixMilli(), a.Debut.UnixMilli())+1, 10))
	if c.aucunLog(ctx, v, t) {
		return &logsAlerte{Absentes: true}
	}
	return &logsAlerte{Texte: texte, Lien: "/logs?" + v.Encode()}
}

// regleDeJournal : l'adresse de ces alertes a été lue dans un journal (les
// autres viennent du réseau : port ouvert, adresse sur une liste…).
func regleDeJournal(regle string) bool {
	switch regle {
	case "AttaquesWeb", "AdresseBloqueePasse", "TraficWebScan", "WindowsConnexionsRatees", "MailMotDePasseVole":
		return true
	}
	return regleSSH(regle)
}

// rechercheDeLAlerte : recherche et durée d'une alerte sur les logs (SPEC § 354).
func (c *Console) rechercheDeLAlerte(ctx context.Context, nom string) (url.Values, int) {
	l, err := c.listerAlertesLogs(ctx)
	if err != nil {
		return nil, 0
	}
	for _, x := range l {
		if x.Nom == nom {
			if s, _, err := requeteAlerte(x.Requete); err == nil {
				v, _ := url.ParseQuery(s)
				return v, x.Minutes
			}
		}
	}
	return nil, 0
}

// aucunLog : vrai seulement si la recherche a été menée au bout sans rien
// trouver ; dans le doute (serveur occupé, trop long), le lien est montré.
func (c *Console) aucunLog(ctx context.Context, v url.Values, t time.Time) bool {
	f, err := lireFiltresLogs(v, t)
	if err != nil {
		return false
	}
	ctx, fin := context.WithTimeout(ctx, attenteLogsAlerte)
	defer fin()
	r, _, liberer, vide, err := c.preparerRecherche(ctx, f.requete(1))
	defer liberer()
	if err != nil || vide {
		return vide
	}
	lim := journaux.LimitesRechercheDefaut()
	lim.Duree, lim.MaxOctets = attenteLogsAlerte, octetsDirect
	res, err := c.opt.Logs.Chercher(ctx, r, lim)
	return cmp.Or(err, ctx.Err()) == nil && len(res.Lignes) == 0 && !res.Arrete
}
