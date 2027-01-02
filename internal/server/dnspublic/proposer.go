// SPDX-License-Identifier: GPL-3.0-or-later

package dnspublic

import (
	"slices"
	"strings"

	"golang.org/x/net/publicsuffix"
)

// Ligne à écrire dans le DNS pour corriger un point (SPEC § 470). Rien n'est
// proposé quand la bonne ligne dépend de ce que mirador ne sait pas : mieux
// vaut rien qu'une ligne qui ferait refuser de vrais mails.
type Ligne struct {
	Nom, Type, Valeur string
	Note              string // en français, traduit à l'affichage
}

const (
	noteSansMail   = "Seulement si ce domaine n'envoie jamais de mail."
	noteSPF        = "« mx » : les serveurs qui reçoivent vos mails les envoient aussi. Si un autre service écrit en votre nom (lettre d'information, facturation), l'ajouter avant « ~all »."
	noteSPFFin     = "Vérifier que tous vos serveurs d'envoi sont dans la ligne avant de l'écrire."
	noteDMARC      = "« rua » : l'adresse qui recevra les rapports. Les lire deux semaines, puis passer à « p=quarantine »."
	noteDMARCSuite = "D'abord vérifier dans les rapports que vos vrais mails passent."
	noteDKIM       = "La clé publique de votre serveur de messagerie."
)

// Proposer : la ligne pour ce point (« SPF », « DKIM », « DMARC ») ; ok faux :
// rien de sûr à proposer.
func (d Domaine) Proposer(nom, quoi string, cle Cle) (l Ligne, ok bool) {
	l = Ligne{Nom: nom, Type: "TXT"}
	// MTA-STS sans réponse : les serveurs de mails n'ont encore jamais pu être
	// lus, on ne sait pas si le domaine en reçoit.
	sansMail := !d.Recoit && d.MTASTS.Texte != pasDeReponse && (d.SPF.Detail == "" || d.SPF.Detail == "v=spf1 -all") && d.DKIM.Etat != OK && cle.Publique == ""
	switch quoi {
	case "SPF":
		return d.proposerSPF(l, sansMail)
	case "DMARC":
		return d.proposerDMARC(l, sansMail)
	case "DKIM":
		if cle.Publique == "" || cle.Selecteur == "" || d.DKIM.Etat != Attention && d.DKIM.Etat != Erreur || d.DKIM.Texte == dkimEnEssai {
			return l, false
		}
		cle.Publique = strings.Join(strings.Fields(cle.Publique), "")
		genre := "rsa"
		if len(cle.Publique) < 60 { // 44 caractères ; la plus petite clé RSA en a 200
			genre = "ed25519"
		}
		l.Nom, l.Valeur, l.Note = cle.Selecteur+"._domainkey."+nom, "v=DKIM1; k="+genre+"; p="+cle.Publique, noteDKIM
		return l, true
	}
	return l, false
}

func (d Domaine) proposerSPF(l Ligne, sansMail bool) (Ligne, bool) {
	const debut = "v=spf1"
	switch texte := d.SPF.Texte; {
	case texte == spfAbsent && sansMail:
		l.Valeur, l.Note = debut+" -all", noteSansMail
	case texte == spfAbsent && d.Recoit:
		l.Valeur, l.Note = debut+" mx ~all", noteSPF
	case strings.HasSuffix(d.SPF.Detail, "…"): // coupée : la recopier la casserait
		return l, false
	case texte == spfToutInternet, texte == spfNeDemandeRien, texte == spfIncomplet:
		mots := strings.Fields(d.SPF.Detail)
		i := slices.IndexFunc(mots, func(m string) bool { return strings.EqualFold(strings.TrimLeft(m, "+?"), "all") })
		switch {
		case i > 0: // ce qui suit ne compte pas
			mots = append(mots[:i], "~all")
		case texte == spfIncomplet && !slices.ContainsFunc(mots, func(m string) bool { return strings.HasPrefix(strings.ToLower(m), "redirect=") }):
			mots = append(mots, "~all")
		default: // la fin est dans une règle incluse
			return l, false
		}
		l.Valeur, l.Note = strings.Join(mots, " "), noteSPFFin
	default:
		return l, false
	}
	return l, true
}

func (d Domaine) proposerDMARC(l Ligne, sansMail bool) (Ligne, bool) {
	nom := l.Nom
	l.Nom = "_dmarc." + nom
	switch texte := d.DMARC.Texte; {
	case texte == dmarcAbsent && d.DMARC.Detail == "" && sansMail:
		l.Valeur, l.Note = "v=DMARC1; p=reject", noteSansMail
	case texte == dmarcAbsent && d.DMARC.Detail == "":
		l.Valeur, l.Note = "v=DMARC1; p=none; rua=mailto:postmaster@"+nom, noteDMARC
	case texte == dmarcSurveille:
		// Un sous-domaine suit la règle du domaine principal : c'est celle-là
		// qu'il faut changer.
		if p, err := publicsuffix.EffectiveTLDPlusOne(nom); err != nil || p != nom || strings.HasSuffix(d.DMARC.Detail, "…") {
			return l, false
		}
		var mots []string
		for _, m := range strings.Split(d.DMARC.Detail, ";") {
			if m = strings.TrimSpace(m); m == "" {
				continue
			}
			if k, _, _ := strings.Cut(m, "="); strings.EqualFold(strings.TrimSpace(k), "p") {
				m = "p=quarantine"
			}
			mots = append(mots, m)
		}
		if !slices.Contains(mots, "p=quarantine") {
			return l, false
		}
		l.Valeur, l.Note = strings.Join(mots, "; "), noteDMARCSuite
	default:
		return l, false
	}
	return l, true
}
