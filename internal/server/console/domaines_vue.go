// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/dnspublic"
	"mirador-stack/internal/server/domaines"
)

// Page Domaines plus courte (SPEC § 534) : points regroupés par domaine,
// chiffres en tête, frise des fins, une seule liste de protections. Tout vient
// de ce que lireDomaines a déjà lu : aucune lecture en plus.

// --- Points à faire, par domaine -------------------------------------------------

// groupeAFaire : un domaine et ses points, le plus grave d'abord.
type groupeAFaire struct {
	Domaine, Lien, Gravite string
	Points                 []pointAFaire
	Resume                 string // titres, pour le volet fermé
	Ouvert                 bool
}

// pointAFaire : un même genre de point, dit une fois (« Domaine transféré,
// déverrouillé ou suspendu » donnait trois lignes).
type pointAFaire struct {
	aFaireDomaine
	Textes []string
	Cles   []string // « C'est voulu » les accepte ensemble
}

// reunirPoints : points du même titre et du même domaine en un seul. Ceux qui ont
// une ligne DNS à écrire restent à part, chacun avec la sienne.
func reunirPoints(lg i18n.Langue, l []aFaireDomaine) (out []pointAFaire) {
	rang := map[string]int{}
	for _, x := range l {
		cle := x.Gravite + "|" + x.Domaine + "|" + x.Titre
		i, vu := rang[cle]
		if !vu || len(x.Lignes) > 0 || len(out[i].Lignes) > 0 {
			i = len(out)
			rang[cle] = i
			out = append(out, pointAFaire{aFaireDomaine: x})
		}
		if x.Texte != "" {
			out[i].Textes = append(out[i].Textes, i18n.T(lg, x.Texte))
		}
		if x.Cle != "" {
			out[i].Cles = append(out[i].Cles, x.Cle)
		}
	}
	return out
}

// grouperAFaire : un volet par domaine principal ; l est déjà trié, le domaine
// le plus touché vient donc en premier.
func grouperAFaire(lg i18n.Langue, l []aFaireDomaine) (out []groupeAFaire) {
	rang := map[string]int{}
	for _, x := range reunirPoints(lg, l) {
		nom := cmp.Or(domaines.Principal(x.Domaine), x.Domaine)
		i, vu := rang[nom]
		if !vu {
			i = len(out)
			rang[nom] = i
			out = append(out, groupeAFaire{Domaine: nom, Lien: lienDomaine(nom), Gravite: x.Gravite})
		}
		out[i].Points = append(out[i].Points, x)
	}
	for i := range out {
		var titres []string
		for _, p := range out[i].Points {
			if t := i18n.T(lg, p.Titre); !slices.Contains(titres, t) {
				titres = append(titres, t)
			}
		}
		out[i].Resume = strings.Join(titres, ", ")
		out[i].Ouvert = i == 0 // les autres : leur résumé suffit
	}
	return out
}

// --- Chiffres en tête ---------------------------------------------------------------

type tuileDomaine struct{ Titre, Valeur, Note, Classe, Ancre string }

func classeTuile(etat string) string {
	return map[string]string{"erreur": "critique", "attention": "avert", "ok": "bon"}[etat]
}

func tuilesDomaines(lg i18n.Langue, d *donneesDomaines) (out []tuileDomaine) {
	var premier *domaines.Domaine
	for i, x := range d.domaines {
		if !x.Expire.IsZero() && (premier == nil || x.Expire.Before(premier.Expire)) {
			premier = &d.domaines[i]
		}
	}
	if premier != nil {
		for _, l := range d.Lignes {
			if e := l.Expiration; e != nil && e.Nom == premier.Nom {
				out = append(out, tuileDomaine{i18n.T(lg, "Prochaine fin de domaine"), e.Expire, premier.Nom, classeTuile(e.Classe), "fins"})
				break
			}
		}
	}
	a := tuileDomaine{Titre: i18n.T(lg, "À corriger"), Valeur: "0", Note: i18n.T(lg, "rien à corriger"), Classe: "bon", Ancre: "a-faire"}
	if n := len(d.AFaire); n > 0 {
		points := 0
		for _, g := range d.AFaire {
			points += len(g.Points)
		}
		a.Valeur, a.Note, a.Classe = strconv.Itoa(points), accorderTexteL(lg, i18n.Tf(lg, "sur %d domaine(s)", n)), classeTuile(d.AFaire[0].Gravite)
	}
	out = append(out, a)
	var cert *ligneDomainePage
	for i, l := range d.Lignes {
		if !l.fin.IsZero() && (cert == nil || l.fin.Before(cert.fin)) {
			cert = &d.Lignes[i]
		}
	}
	if cert != nil {
		out = append(out, tuileDomaine{i18n.T(lg, "Prochaine fin de certificat"), cert.Certif, cert.SiteCertif, classeTuile(cert.ClasseCert), "domaines"})
	}
	if d.Total != "" {
		out = append(out, tuileDomaine{i18n.T(lg, "Prix par an"), d.Total + " " + d.Devise, i18n.T(lg, "d'après vos notes"), "", "domaines"})
	}
	return out
}

// --- Fins de domaine, 12 mois ----------------------------------------------------------

type moisDomaines struct {
	Nom    string
	Annee  int // écrite au premier mois et en janvier ; 0 sinon
	Lignes []finDomaine
}

type finDomaine struct {
	Nom, Lien, Jour, Classe string
	Auto                    bool // renouvelé tout seul, d'après la note
}

type finsDomaines struct {
	Mois     []moisDomaines
	Apres    []finDomaine // dans plus d'un an
	SansDate []finDomaine
	Vide     bool // rien dans les 12 mois
}

func finsParMois(lg i18n.Langue, ds []domaines.Domaine, notes map[string]domaines.Note, t time.Time) *finsDomaines {
	if len(ds) == 0 {
		return nil
	}
	f := &finsDomaines{Vide: true}
	t = t.In(fuseau.Load())
	debut := time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, t.Location())
	for i := range 12 {
		m := debut.AddDate(0, i, 0)
		x := moisDomaines{Nom: strings.Fields(moisL(lg, m))[0]}
		if i == 0 || m.Month() == time.January {
			x.Annee = m.Year()
		}
		f.Mois = append(f.Mois, x)
	}
	lignes := lignesDomainesL(lg, ds, t)
	ordre := make([]int, len(ds))
	for i := range ordre {
		ordre[i] = i
	}
	slices.SortStableFunc(ordre, func(a, b int) int { return ds[a].Expire.Compare(ds[b].Expire) })
	for _, i := range ordre {
		x := finDomaine{Nom: ds[i].Nom, Lien: lienDomaine(ds[i].Nom), Classe: lignes[i].Classe, Auto: notes[ds[i].Nom].Renouvellement == domaines.RenouvelleAuto}
		if ds[i].Expire.IsZero() {
			f.SansDate = append(f.SansDate, x)
			continue
		}
		e := ds[i].Expire.In(t.Location())
		x.Jour = e.Format("02/01")
		switch n := (e.Year()-debut.Year())*12 + int(e.Month()-debut.Month()); {
		case n >= 12:
			x.Jour = e.Format("02/01/2006")
			f.Apres = append(f.Apres, x)
		default: // déjà fini : au premier mois, en rouge
			n, f.Vide = max(n, 0), false
			f.Mois[n].Lignes = append(f.Mois[n].Lignes, x)
		}
	}
	return f
}

// --- Protections, en une liste --------------------------------------------------------

type protectionsDomaine struct {
	Domaine string
	Connu   bool
	Groupes []groupeProtections
}

type groupeProtections struct {
	Titre, Ancre string // ancre : sur le premier domaine seulement
	Lignes       []protection
}

type protection struct {
	Nom string
	dnspublic.Point
	Permises   []string // CAA : autorités permises
	DNS        []string // CAA : lignes proposées
	Oubliees   []string // CAA : vues sur un certificat, pas permises
	Facultatif bool
}

type bilanProtections struct{ Bonnes, ARevoir, Autres int }

// protectionsDe : une ligne par protection ; les trois tableaux d'une ligne
// répétaient le nom du domaine.
func protectionsDe(ds []domaineMail, caa []ligneCAA) (out []protectionsDomaine, b bilanProtections) {
	for i, d := range ds {
		p := protectionsDomaine{Domaine: d.Nom, Connu: d.Connu}
		ancre := func(s string) string {
			if i > 0 {
				return ""
			}
			return s
		}
		faux := groupeProtections{Titre: "Faux mails en votre nom", Ancre: ancre("mails")}
		for _, x := range []dnspublic.PointNomme{{Nom: "SPF", Point: &ds[i].SPF}, {Nom: "DKIM", Point: &ds[i].DKIM}, {Nom: "DMARC", Point: &ds[i].DMARC}} {
			faux.Lignes = append(faux.Lignes, protection{Nom: x.Nom, Point: *x.Point})
		}
		arrivee := groupeProtections{Titre: "Chiffrement à l'arrivée", Ancre: ancre("livraison")}
		for _, x := range d.Livraison() {
			y := protection{Nom: x.Nom, Point: *x.Point, Facultatif: true}
			y.Texte = strings.TrimSuffix(y.Texte, " (facultatif)") // déjà dit par la pastille
			arrivee.Lignes = append(arrivee.Lignes, y)
		}
		p.Groupes = []groupeProtections{faux, arrivee}
		for _, l := range caa {
			if l.Domaine != d.Nom || !l.Connu {
				continue
			}
			x := protection{Nom: "CAA", Point: l.Point, Permises: l.Permises, DNS: l.Lignes, Oubliees: l.Oubliees, Facultatif: true}
			p.Groupes = append(p.Groupes, groupeProtections{Titre: "Certificats", Ancre: ancre("caa"), Lignes: []protection{x}})
		}
		if p.Connu {
			for _, g := range p.Groupes {
				for _, x := range g.Lignes {
					switch x.Etat {
					case dnspublic.OK:
						b.Bonnes++
					case dnspublic.Erreur, dnspublic.Attention:
						b.ARevoir++
					default:
						b.Autres++
					}
				}
			}
		}
		out = append(out, p)
	}
	return out, b
}
