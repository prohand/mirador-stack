// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/notif"
)

// Messages de la page « Cybersécurité » (SPEC § 488) : départ prévu, et
// rapport du mois fini. Canaux de l'info, sans son, à partir de l'heure du
// résumé de la semaine. Chacun est noté avant l'envoi : un envoi raté n'est
// pas répété toutes les dix minutes.

const (
	cleDepartsDits = "cyber.departs_dits" // JSON : personne → dernière étape dite
	cleRapportDit  = "cyber.rapport_dit"  // JSON : AAAA-MM
	retardMessage  = 3                    // jours : au-delà (serveur éteint), plus rien n'est envoyé
)

// messagesCyber : langue et adresse de l'interface ; faux : pas l'heure.
func (c *Console) messagesCyber(ctx context.Context, t time.Time) (l i18n.Langue, base string, ok bool) {
	if c.informer == nil {
		return l, "", false
	}
	h, m, _ := heureMinute(c.lireResume(ctx).Heure)
	if x := t.In(fuseau.Load()); x.Hour()*60+x.Minute() < h*60+m {
		return l, "", false
	}
	r, err := notif.LireReglages(ctx, c.db)
	if err != nil {
		return l, "", false
	}
	return i18n.Lire(r.Langue), strings.TrimRight(r.Lien, "/"), true
}

func (c *Console) noterDit(ctx context.Context, cle string, v any, t time.Time) bool {
	brut, err := json.Marshal(v)
	if err == nil {
		_, err = c.db.ExecContext(ctx, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, ?, 'mirador')
			ON CONFLICT(cle) DO UPDATE SET valeur = excluded.valeur, modifie_le = excluded.modifie_le`, cle, string(brut), t.Unix())
	}
	if err != nil {
		c.journal.Warn("cybersécurité : message pas envoyé", "erreur", err)
	}
	return err == nil
}

// direDeparts : sept jours avant, puis une fois le dernier jour passé.
func (c *Console) direDeparts(ctx context.Context, t time.Time) {
	var aDire []Personne
	for _, x := range c.lirePersonnes(ctx) {
		if fin, ok := x.finPrevue(); ok && (x.departProche(t) || x.Depart == fin.Unix() && t.Before(fin.AddDate(0, 0, retardMessage))) {
			aDire = append(aDire, x)
		}
	}
	if len(aDire) == 0 {
		return
	}
	l, base, ok := c.messagesCyber(ctx, t)
	if !ok {
		return
	}
	var dits map[string]string
	if _, err := lireJSONReglage(ctx, c.db, cleDepartsDits, &dits); err != nil {
		return
	}
	nouveaux := map[string]string{} // seulement les départs du moment : la liste ne grossit pas
	var textes []string
	suivi, lectures := suivreLectures(ctx)
	var p *accesParc
	for _, x := range aDire {
		etape := "avant " + x.Prevu
		if x.Depart > 0 {
			etape = "parti " + x.Prevu
		}
		if nouveaux[x.ID] = etape; dits[x.ID] == etape {
			continue
		}
		if p == nil {
			a := c.lireAcces(suivi, t)
			p = &a
		}
		n := p.de(x).Ouverts
		texte := i18n.Tf(l, "👋 %s : dernier jour le %s.", x.Nom, x.DernierJour()) + "\n" + i18n.Tf(l, "Accès ouverts, à fermer ensuite : %d.", n)
		if x.Depart > 0 {
			if texte = i18n.Tf(l, "👋 %s : dernier jour passé.", x.Nom) + "\n"; n > 0 {
				texte += i18n.Tf(l, "Accès encore ouverts, à fermer : %d.", n)
			} else {
				texte += i18n.T(l, "Aucun accès ouvert connu.")
			}
		}
		if base != "" {
			texte += "\n" + base + vuePersonnesU + "&personne=" + url.QueryEscape(x.ID)
		}
		textes = append(textes, texte)
	}
	// Une lecture a manqué : le nombre d'accès serait faux. Au prochain passage.
	if len(textes) == 0 || lectures.ratee.Load() || !c.noterDit(ctx, cleDepartsDits, nouveaux, t) {
		return
	}
	for _, x := range textes {
		c.informer(ctx, "depart-personne", x)
	}
}

// essaiRapport : « Envoyer maintenant ». Le dernier mois fini ; s'il n'a pas de
// rapport, le mois en cours. L'envoi du 1er partira quand même.
func (c *Console) essaiRapport(ctx context.Context, t time.Time) (string, error) {
	r, err := notif.LireReglages(ctx, c.db)
	if err != nil {
		return "", err
	}
	l, x := i18n.Lire(r.Langue), t.In(fuseau.Load())
	v := c.vueRapport(ctx, l, time.Date(x.Year(), x.Month(), 0, 0, 0, 0, 0, fuseau.Load()).Format("2006-01"), t)
	if v.Rien || !v.Fini {
		v = c.vueRapport(ctx, l, "", t)
	}
	return texteRapportMois(l, v, strings.TrimRight(r.Lien, "/")), nil
}

// direRapport : le rapport du mois qui vient de finir, une fois figé.
func (c *Console) direRapport(ctx context.Context, t time.Time) {
	x := t.In(fuseau.Load())
	if x.Day() > retardMessage || c.lireResume(ctx).SansMois {
		return
	}
	mois := time.Date(x.Year(), x.Month(), 0, 0, 0, 0, 0, fuseau.Load()).Format("2006-01")
	l, base, ok := c.messagesCyber(ctx, t)
	if !ok {
		return
	}
	var dit string
	if _, err := lireJSONReglage(ctx, c.db, cleRapportDit, &dit); err != nil || dit == mois {
		return
	}
	v := c.vueRapport(ctx, l, mois, t)
	if v.Rien || !v.Fini || !c.noterDit(ctx, cleRapportDit, mois, t) {
		return
	}
	c.informer(ctx, "rapport-securite", texteRapportMois(l, v, base))
}

// texteRapportMois : les chiffres du mois, et ceux d'avant entre parenthèses.
func texteRapportMois(l i18n.Langue, v vueRapport, base string) string {
	b := []string{"🛡️ " + i18n.Tf(l, "Mirador · sécurité, %s", v.Titre)}
	ligne := func(nom string, n, avant int, toujours bool) {
		if n == 0 && !toujours {
			return
		}
		s := i18n.T(l, nom) + i18n.T(l, " : ") + i18n.Valeur(l, nombreLisible(n))
		if v.Avant.Nom != "" && avant > 0 {
			s += " (" + v.Avant.Nom + i18n.T(l, " : ") + i18n.Valeur(l, nombreLisible(avant)) + ")"
		}
		b = append(b, s)
	}
	ligne("Points réglés", v.NbRegles, v.Avant.Regles, true)
	ouverts := "Points ouverts à la fin du mois"
	if v.EnCours {
		ouverts = "Points ouverts"
	}
	ligne(ouverts, v.Ouverts, v.Avant.Ouverts, true)
	ligne("Points graves", v.Graves, 0, false)
	ligne("Alertes de sécurité", v.Alertes, v.Avant.Alertes, false)
	ligne("Connexions SSH ratées", v.SSH, v.Avant.SSH, false)
	ligne("Mots de passe de messagerie refusés", v.Mail, v.Avant.Mail, false)
	ligne("Blocages des pare-feu", v.Flux, v.Avant.Flux, false)
	for _, d := range v.Departs {
		if d.Reste > 0 {
			b = append(b, i18n.Tf(l, "👋 %s : %d accès à fermer", d.Nom, d.Reste))
		}
	}
	if base != "" {
		b = append(b, base+"/cybersecurity?vue=rapport&mois="+v.Mois)
	}
	return strings.Join(b, "\n")
}
