// SPDX-License-Identifier: GPL-3.0-or-later

package dnspublic

import (
	"context"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/net/publicsuffix"
)

// À qui un domaine demande ses rapports DMARC et TLS, et la ligne à écrire
// pour les recevoir dans la boîte que mirador lit (SPEC § 473).

// Etats d'une demande.
const (
	RapportsIci        = "ici"      // demandés à cette boîte
	RapportsAilleurs   = "ailleurs" // à une autre adresse
	RapportsNon        = "non"
	RapportsSansAccord = "accord" // l'autre domaine n'a pas dit oui
	RapportsInconnu    = "inconnu"
)

// Demande de rapports d'un domaine. Vide : sans objet pour lui.
type Demande struct {
	DMARC, TLS         string
	VersDMARC, VersTLS []string // autres adresses
	Lignes             []Ligne
}

const (
	noteRapportsDMARC  = "Demande les rapports sur les faux mails. Le reste de la ligne ne change pas."
	noteRapportsNeuf   = "« p=none » : les mails arrivent comme avant, seuls les rapports sont demandés."
	noteRapportsTLS    = "Demande les rapports sur le chiffrement. Facultatif."
	noteRapportsAccord = "La boîte est sur un autre domaine : sans cette ligne chez lui, les rapports ne partent pas."
)

// Une adresse avec « , », « ; » ou « ! » demanderait un codage à part.
var adresseSimple = regexp.MustCompile(`^[a-z0-9._+=-]+@[a-z0-9.-]+\.[a-z0-9-]+$`)

// DemanderRapports : ce que le DNS de nom demande, et ce qu'il manque pour que
// les rapports arrivent dans boite.
func (d Domaine) DemanderRapports(nom, boite string) (r Demande) {
	boite = strings.ToLower(boite)
	simple := adresseSimple.MatchString(boite)
	hote := boite[strings.LastIndex(boite, "@")+1:]
	// Un sous-domaine suit le DMARC du domaine principal : rien à y écrire.
	if principal(nom) == nom {
		r.DMARC, r.VersDMARC = demande(d.DMARC, boite)
		absente := d.DMARC.Texte == dmarcAbsent && d.DMARC.Detail == ""
		if absente {
			r.DMARC = RapportsNon
		}
		if r.DMARC == RapportsIci && slices.Contains(d.SansAccord, hote) {
			r.DMARC = RapportsSansAccord
		}
		if simple && (r.DMARC == RapportsNon || r.DMARC == RapportsAilleurs) {
			l := Ligne{Nom: "_dmarc." + nom, Type: "TXT", Valeur: avecRua(d.DMARC.Detail, boite), Note: noteRapportsDMARC}
			if absente {
				l.Valeur, l.Note = "v=DMARC1; p=none; rua=mailto:"+boite, noteRapportsNeuf
			}
			r.Lignes = append(r.Lignes, l)
		}
		if simple && r.DMARC != RapportsInconnu && r.DMARC != RapportsIci && principal(hote) != nom {
			r.Lignes = append(r.Lignes, Ligne{Nom: nom + "._report._dmarc." + hote, Type: "TXT", Valeur: "v=DMARC1", Note: noteRapportsAccord})
		}
	}
	if !d.Recoit {
		return r
	}
	r.TLS, r.VersTLS = demande(d.TLSRPT, boite)
	absente := d.TLSRPT == Point{Texte: facultatif.Texte, Vu: d.TLSRPT.Vu}
	if absente {
		r.TLS = RapportsNon
	}
	if simple && (r.TLS == RapportsNon || r.TLS == RapportsAilleurs) {
		l := Ligne{Nom: "_smtp._tls." + nom, Type: "TXT", Valeur: avecRua(d.TLSRPT.Detail, boite), Note: noteRapportsTLS}
		if absente {
			l.Valeur = "v=TLSRPTv1; rua=mailto:" + boite
		}
		r.Lignes = append(r.Lignes, l)
	}
	return r
}

func principal(nom string) string {
	p, _ := publicsuffix.EffectiveTLDPlusOne(nom)
	return p
}

// demande : à qui la ligne lue envoie. Coupée ou écrite deux fois : on ne sait
// pas, et la recopier la casserait.
func demande(p Point, boite string) (etat string, vers []string) {
	if p.Detail == "" || strings.HasSuffix(p.Detail, "…") || strings.Contains(p.Detail, " | ") {
		return RapportsInconnu, nil
	}
	vers = destinataires(p.Detail)
	switch {
	case slices.Contains(vers, boite):
		return RapportsIci, nil
	case len(vers) > 0:
		return RapportsAilleurs, vers
	}
	return RapportsNon, nil
}

func cleRua(mot string) (valeur string, ok bool) {
	k, v, ok := strings.Cut(mot, "=")
	return strings.TrimSpace(v), ok && strings.EqualFold(strings.TrimSpace(k), "rua")
}

// destinataires : adresses de « rua= », sans « mailto: » ni taille (« !10m »).
func destinataires(ligne string) (out []string) {
	for _, m := range strings.Split(ligne, ";") {
		v, ok := cleRua(m)
		if !ok {
			continue
		}
		for _, x := range strings.Split(v, ",") {
			x = strings.ToLower(strings.TrimSpace(x))
			if a, ok := strings.CutPrefix(x, "mailto:"); ok {
				x, _, _ = strings.Cut(a, "!")
			}
			if x != "" && !slices.Contains(out, x) {
				out = append(out, x)
			}
		}
	}
	return out
}

// avecRua : la même ligne, avec la boîte en plus des adresses déjà là.
func avecRua(ligne, boite string) string {
	var mots []string
	fait := false
	for _, m := range strings.Split(ligne, ";") {
		if m = strings.TrimSpace(m); m == "" {
			continue
		}
		if v, ok := cleRua(m); ok && !fait {
			fait = true
			if m = "rua="; v != "" {
				m += v + ","
			}
			m += "mailto:" + boite
		}
		mots = append(mots, m)
	}
	if !fait {
		mots = append(mots, "rua=mailto:"+boite)
	}
	return strings.Join(mots, "; ")
}

// sansAccord : domaines des boîtes de « rua= » qui n'ont pas dit oui aux
// rapports de d (RFC 7489 § 7.1) : les autres serveurs n'envoient alors rien.
// Sans réponse du DNS : rien n'est dit.
func (s *Suivi) sansAccord(ctx context.Context, d string, p Point) (out []string) {
	if principal(d) != d {
		return nil
	}
	hotes := []string{}
	for _, a := range destinataires(p.valeur) {
		_, h, ok := strings.Cut(a, "@")
		if ok && principal(h) != d && principal(h) != "" && !slices.Contains(hotes, h) {
			hotes = append(hotes, h)
		}
	}
	for _, h := range hotes[:min(len(hotes), 5)] {
		if l, err := s.txt(ctx, d+"._report._dmarc."+h); err == nil && len(debute(l, "v=DMARC1")) == 0 {
			out = append(out, h)
		}
	}
	return out
}
