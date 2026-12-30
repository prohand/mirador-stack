// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/dnspublic"
	"mirador-stack/internal/server/domaines"
)

// Domaines (SPEC § 470) : points à traiter tirés du registre et de l'adresse
// des sites, et la liste « À faire » de la page Domaines. Les mêmes points sont
// dans Cybersécurité : « C'est voulu » vaut aux deux endroits.

// registreCyber : domaine transféré ou suspendu, et domaines sans verrou.
func (c *Console) registreCyber(ctx context.Context) (graves, sansVerrou groupeCyber) {
	graves = groupeCyber{Gravite: "erreur", Titre: "Domaine transféré, déverrouillé ou suspendu",
		Aide: "Lu chez le registre. Un domaine transféré ailleurs est perdu : site, mails, certificats. Si c'est vous : « C'est voulu ». Sinon : se connecter tout de suite chez le bureau d'enregistrement, refuser le transfert, changer le mot de passe et remettre le verrou."}
	sansVerrou = groupeCyber{Gravite: "info", Titre: "Domaines sans verrou de transfert",
		Aide: "Le verrou empêche de transférer le domaine ailleurs sans votre accord. Une case à cocher chez le bureau d'enregistrement, gratuite presque partout."}
	ds, err := domaines.Lister(ctx, c.db)
	c.lectureRatee(ctx, "domaines", err)
	for _, d := range ds {
		vus := map[string]bool{}
		ajouter := func(quoi, detail string, le int64) {
			vus[quoi] = true
			l := ligneCyber{Objet: d.Nom, Texte: quoi, Cle: coupeCle("registre|" + d.Nom + "|" + quoi + detail), Lien: lienDomaine(d.Nom) + "#registre", Voir: "Voir le domaine"}
			if le > 0 {
				l.Depuis = time.Unix(le, 0)
			}
			graves.Lignes = append(graves.Lignes, l)
		}
		for _, x := range d.Registre.Recents() {
			detail := ""
			if x.Quoi == domaines.QuoiBureau { // un autre bureau encore : à revoir
				detail = "|" + d.Registre.Bureau
			}
			ajouter(x.Quoi, detail, x.Le)
		}
		// Déjà ainsi à la première lecture : à dire aussi.
		if d.Registre.Transfert() && !vus[domaines.QuoiTransfert] {
			ajouter(domaines.QuoiTransfert, "", 0)
		}
		if d.Registre.Suspendu() && !vus[domaines.QuoiSuspendu] {
			ajouter(domaines.QuoiSuspendu, "", 0)
		}
		if d.SansVerrou() && !vus[domaines.QuoiVerrou] {
			sansVerrou.Lignes = append(sansVerrou.Lignes, ligneCyber{Objet: d.Nom, Cle: coupeCle("verrou|" + d.Nom), Lien: lienDomaine(d.Nom) + "#registre", Voir: "Voir le domaine"})
		}
	}
	return graves, sansVerrou
}

// sitesCyber : sites partis vers une adresse inconnue, et alias dans le vide.
func (c *Console) sitesCyber(ctx context.Context, dns map[string]dnspublic.Domaine) (adresses, perdus groupeCyber) {
	adresses = groupeCyber{Gravite: "attention", Titre: "Site qui mène à une adresse inconnue",
		Aide: "Toutes ses adresses ont changé, vers une qui n'est à aucune de vos machines. Souvent un nouvel hébergeur ou un CDN : « C'est voulu ». Sinon, les visiteurs sont peut-être envoyés vers une copie du site : vérifier le DNS et changer son mot de passe."}
	perdus = groupeCyber{Gravite: "attention", Titre: "Sous-domaines qui mènent à un nom disparu",
		Aide: "L'alias (CNAME) est encore dans votre DNS, mais le nom au bout n'existe plus. Souvent un service arrêté : quelqu'un d'autre peut parfois reprendre ce nom et parler en votre nom. Retirer la ligne du DNS."}
	siennes, err := c.AdressesSiennes(ctx)
	c.lectureRatee(ctx, "adresses de vos machines", err)
	for d, x := range dns {
		for _, y := range x.Detournes(siennes) {
			adresses.Lignes = append(adresses.Lignes, ligneCyber{Objet: d, Texte: nomsCourts(y.Hotes) + " → " + y.Apres, Depuis: time.Unix(y.Le, 0),
				Cle: coupeCle("site|" + d + "|" + y.Apres), Lien: lienDomaine(d) + "#sites", Voir: "Voir le domaine"})
		}
		for h, y := range x.Hotes {
			if y.Perdu {
				perdus.Lignes = append(perdus.Lignes, ligneCyber{Objet: h, Texte: "→ " + y.Alias, Cle: coupeCle("alias|" + h + "|" + y.Alias), Lien: lienDomaine(d) + "#sites", Voir: "Voir le domaine"})
			}
		}
	}
	return adresses, perdus
}

// --- « À faire » -------------------------------------------------------------------

type aFaireDomaine struct {
	Gravite string
	Domaine string
	Titre   string // en français, traduit à l'affichage
	Texte   string
	Aide    string
	Lien    string
	Cle     string            // « C'est voulu » ; vide : pas de bouton
	Lignes  []dnspublic.Ligne // à écrire dans le DNS
	rang    int               // le même genre de point reste groupé
}

// aFaireDomaines : ce qui ne va pas, le plus grave d'abord, avec la ligne DNS à
// écrire quand mirador en est sûr. Les points acceptés n'y sont plus.
func (c *Console) aFaireDomaines(ctx context.Context, lg i18n.Langue, d *donneesDomaines, t time.Time) (out []aFaireDomaine) {
	accepte := clesAcceptees(c.lireCyberAcceptes(ctx))
	ajouter := func(rang int, x aFaireDomaine) {
		x.rang = rang
		if x.Lien == "" {
			x.Lien = lienDomaine(x.Domaine)
		}
		out = append(out, x)
	}
	urgent := func(classe string) bool { return classe == "erreur" || classe == "attention" }
	faits := map[string]bool{}
	for _, l := range d.Lignes {
		if e := l.Expiration; e != nil && urgent(e.Classe) && !faits[e.Nom] {
			faits[e.Nom] = true
			x := aFaireDomaine{Gravite: e.Classe, Domaine: e.Nom, Titre: "Renouveler le domaine", Texte: i18n.Tf(lg, "expire : %s", e.Expire), Lien: lienDomaine(e.Nom) + "#registre"}
			if d.Notes[e.Nom].Renouvellement == domaines.RenouvelleAuto {
				x.Aide = "Renouvellement automatique d'après votre note : vérifier que la carte de paiement est encore bonne."
			}
			if e.ALaMain {
				x.Aide, x.Lien = "Date écrite dans vos notes : la changer une fois le domaine renouvelé.", lienDomaine(e.Nom)+"#ecrire-note"
			}
			ajouter(0, x)
		}
		if urgent(l.ClasseCert) && !faits["cert "+l.SiteCertif] {
			faits["cert "+l.SiteCertif] = true
			ajouter(1, aFaireDomaine{Gravite: l.ClasseCert, Domaine: l.SiteCertif, Titre: "Renouveler le certificat du site", Texte: i18n.Tf(lg, "expire : %s", l.Certif), Lien: lienDomaine(l.SiteCertif)})
		}
	}
	for i, g := range c.domainesCyber(ctx, t) {
		if g.Titre == titreNomsNouveaux { // rien à faire
			continue
		}
		for _, l := range g.Lignes {
			if !couvert(accepte, l.Cle) {
				ajouter(2+i, aFaireDomaine{Gravite: g.Gravite, Domaine: l.Objet, Titre: g.Titre, Texte: l.Texte, Aide: g.Aide, Lien: l.Lien, Cle: l.Cle})
			}
		}
	}
	for _, m := range d.Mails.Domaines {
		for i, p := range m.Points() {
			cle := cleMail(p.Etat, m.Nom, p.Nom)
			if p.Etat != dnspublic.Erreur && p.Etat != dnspublic.Attention || p.Nom == "CAA" || couvert(accepte, cle) {
				continue
			}
			x := aFaireDomaine{Gravite: p.Etat, Domaine: m.Nom, Titre: p.Nom, Texte: p.Texte, Lien: lienDomaine(m.Nom) + "#mails", Cle: cle}
			if y, ok := m.Proposer(m.Nom, p.Nom, d.Mails.cles[m.Nom]); ok {
				x.Lignes = []dnspublic.Ligne{y}
			}
			ajouter(20+i, x)
		}
	}
	for _, l := range d.CAA {
		if l.Connu && len(l.Oubliees) > 0 {
			ajouter(39, aFaireDomaine{Gravite: "info", Domaine: l.Domaine, Titre: "Autorité vue sur un certificat, mais pas permise (CAA)", Texte: strings.Join(l.Oubliees, ", "),
				Aide: "Encore utilisée ? L'ajouter, sinon son renouvellement sera refusé.", Lien: lienDomaine(l.Domaine) + "#caa"})
		}
		if !l.Connu || l.Limite || couvert(accepte, coupeCle("caa|"+l.Domaine)) {
			continue
		}
		x := aFaireDomaine{Gravite: "info", Domaine: l.Domaine, Titre: "Limiter qui peut créer un certificat (CAA)", Texte: l.Point.Texte, Lien: lienDomaine(l.Domaine) + "#caa", Cle: coupeCle("caa|" + l.Domaine)}
		if len(l.Lignes) > 0 {
			x.Aide = "D'après les autorités déjà vues : vérifier qu'il n'en manque aucune, sinon son renouvellement sera refusé."
		}
		for _, y := range l.Lignes {
			if nom, valeur, ok := strings.Cut(y, ". CAA "); ok {
				x.Lignes = append(x.Lignes, dnspublic.Ligne{Nom: nom, Type: "CAA", Valeur: valeur})
			}
		}
		ajouter(40, x)
	}
	// Sans date, aucune alerte d'expiration : le dire une fois (SPEC § 472).
	for _, x := range d.domaines {
		if cle := coupeCle("date|" + x.Nom); x.Expire.IsZero() && !x.VerifieLe.IsZero() && !couvert(accepte, cle) {
			ajouter(50, aFaireDomaine{Gravite: "info", Domaine: x.Nom, Titre: "Écrire la date d'expiration", Texte: "le registre ne la donne pas : aucune alerte avant la fin",
				Aide: "Elle est sur la facture ou chez le bureau d'enregistrement. Écrite dans les notes du domaine, Mirador prévient 30 jours puis 7 jours avant.", Lien: lienDomaine(x.Nom) + "#ecrire-note", Cle: cle})
		}
	}
	slices.SortStableFunc(out, func(a, b aFaireDomaine) int {
		return cmp.Or(cmp.Compare(rangCyber(a.Gravite), rangCyber(b.Gravite)), cmp.Compare(a.rang, b.rang), cmp.Compare(a.Domaine, b.Domaine))
	})
	return out
}

// cleMail : clé « C'est voulu » d'un domaine mal protégé. quoi : « SPF », ou
// plusieurs, « SPF,DMARC » (tout accepté d'un coup dans Cybersécurité).
func cleMail(gravite, nom, quoi string) string {
	genre := "mail|"
	if gravite == dnspublic.Erreur {
		genre = "mail!|"
	}
	return coupeCle(genre + nom + "|" + quoi)
}
