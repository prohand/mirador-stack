// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"time"

	"mirador-stack/internal/server/messagerie"
)

// Actions sur le serveur de messagerie (SPEC § 380). Éteintes tant qu'aucune
// clé d'écriture n'est saisie ; code 2FA et journal d'audit à chaque fois.

// faitsMail : ce qui est dit une fois l'action faite. %d : combien.
var faitsMail = map[string]string{
	messagerie.QLiberer:    "%d message(s) libéré(s) : livraison en cours",
	messagerie.QLegitime:   "%d message(s) libéré(s) ; l'antispam a appris qu'ils sont bons",
	messagerie.QSpam:       "%d message(s) supprimé(s) ; l'antispam a appris qu'ils sont indésirables",
	messagerie.QEffacer:    "%d message(s) supprimé(s) de la quarantaine",
	messagerie.FRelancer:   "%d message(s) relancé(s) : nouvel essai en cours",
	messagerie.FRetenir:    "%d message(s) retenu(s)",
	messagerie.FReprendre:  "%d message(s) remis dans la file",
	messagerie.FEffacer:    "%d message(s) supprimé(s) de la file",
	messagerie.FTout:       "toute la file est relancée",
	messagerie.Bloquer:     "%d adresse(s) bloquée(s)",
	messagerie.Debloquer:   "%d adresse(s) débloquée(s) dans quelques secondes",
	bloquerMirador:         "%d adresse(s) bloquée(s) dans mirador : vos pare-feu et vos VPS suivront à leur prochaine lecture de la liste",
	messagerie.BoiteCouper: "envoi coupé pour %d boîte(s), avec le mot de passe principal ; retirer aussi leurs mots de passe d'application dans mailcow",
	messagerie.BoiteRendre: "envoi rendu à %d boîte(s)",
}

func (c *Console) agirMail(q *req, f champs) {
	d, ok := c.baseMail(q)
	if !ok {
		return
	}
	action, cibles := f.texte("faire"), slices.Compact(slices.Sorted(slices.Values(q.r.PostForm["cible"])))
	if x := f.texte("adresse_ip"); x != "" && action == messagerie.Bloquer {
		cibles = []string{x}
	}
	vers := map[byte]string{'q': "quarantaine", 'f': "file", 'b': "protection", 'd': "protection", 'm': "protection"}[(action + " ")[0]]
	if strings.HasPrefix(action, "boite-") {
		vers = "boites"
	}
	if vers == "quarantaine" { // le même filtre qu'avant
		vers = quarantaineDe(q.r.PostForm, nil).lien(d)
	} else {
		vers = d.LienVue(vers)
	}
	if action == messagerie.Bloquer && f.texte("retour") == "graphiques" { // parti de là, on y revient
		v := d.valeurs()
		v.Set("vue", "graphiques")
		v.Set("periode", d.periodeGraph(f.texte("periode")).Cle)
		vers = avecValeurs(cheminMail, v)
	}
	texte, connue := faitsMail[action]
	err := func() error {
		if f.texte("serveur") != d.R.ID { // retiré entre-temps : pas sur un autre
			return errors.New("serveur introuvable : recharger la page")
		}
		if !d.Pret || !connue {
			return errors.New("action inconnue")
		}
		if err := c.verifierCode(q); err != nil {
			return err
		}
		if action == bloquerMirador { // noté dans l'audit par la liste
			return c.bloquerPartout(q, &d, cibles)
		}
		if action == messagerie.Bloquer {
			if len(cibles) > 1 { // cochées pour l'autre bouton
				cibles = slices.DeleteFunc(cibles, d.Bloquee)
			}
			if err := c.pasVousMail(q, cibles); err != nil {
				return err
			}
		}
		ctx, fin := context.WithTimeout(q.r.Context(), 45*time.Second)
		defer fin()
		err := d.suivi.Agir(ctx, action, cibles)
		// Même un échec est noté : une partie a pu être faite.
		detail := d.R.Nom + " · " + ciblesAudit(cibles)
		apres := "fait"
		if err != nil {
			apres = err.Error()
		}
		return errors.Join(err, Auditer(context.WithoutCancel(ctx), c.db, q.qui(), "mail_"+strings.ReplaceAll(action, "-", "_"), detail, "", apres, q.ip.String(), q.t))
	}()
	if strings.Contains(texte, "%d") {
		texte = q.Tf(texte, len(cibles))
	}
	c.retour(q, vers, err, texte)
}

// ciblesAudit : toutes, sauf si le texte devient énorme.
func ciblesAudit(l []string) string {
	var b strings.Builder
	for i, x := range l {
		if b.Len()+len(x) > 4000 {
			fmt.Fprintf(&b, " … (%d)", len(l))
			break
		}
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(x)
	}
	return b.String()
}

// aVousMail : vos adresses publiques et la vôtre en ce moment, avec un nom.
func (c *Console) aVousMail(q *req) map[string]string {
	m := c.adressesAVous(q.r.Context())
	m[q.ip.Unmap().String()] = q.T("votre adresse en ce moment")
	return m
}

// pasVousMail : ne pas s'enfermer dehors, ni bloquer ses propres adresses.
func (c *Console) pasVousMail(q *req, cibles []string) error {
	vous := c.aVousMail(q)
	for _, x := range cibles {
		p, err := messagerie.ReseauABloquer(x)
		if err != nil {
			return err
		}
		for a, nom := range vous {
			if b, err := netip.ParseAddr(a); err == nil && p.Contains(b) {
				return fmt.Errorf("adresse à vous : rien n'est bloqué (%s)", nom)
			}
		}
	}
	return nil
}

// PeutBloquer : pas proposé pour ce qui l'est déjà.
func (d donneesMail) PeutBloquer(ip string) bool {
	if !d.Actions || d.Bloquee(ip) || d.AVous[ip] != "" {
		return false
	}
	_, err := messagerie.ReseauABloquer(ip)
	return err == nil
}
