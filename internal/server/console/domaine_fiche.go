// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/dnspublic"
	"mirador-stack/internal/server/domaines"
	"mirador-stack/internal/server/flotte"
	essais "mirador-stack/internal/sondes"
)

// Fiche d'un domaine (SPEC § 470) : tout ce que mirador en sait, au même
// endroit. Comme la page Domaines, rien n'est demandé dehors à l'ouverture.

type donneesDomaine struct {
	donneesDomaines // seulement ce qui touche ce domaine
	Nom             string
	L               ligneDomainePage
	SansDNS         bool // pas suivi dans le DNS
	Sites           []siteDomaine
	EnTrop          int // noms pas lus
	Note            domaines.Note
	Prix            string
	ExpireLe        string
	CreeLe          string
	Protections     []protectionsDomaine
	Bilan           bilanProtections
	SansDate        bool // le registre ne donne pas la date : à écrire dans les notes
}

// siteDomaine : un nom du domaine et vers quoi il mène.
type siteDomaine struct {
	Nom string
	dnspublic.Hote
	Machines string // les vôtres, qui portent cette adresse
	Sondes   []sondeSite
	Lu       bool
}

type sondeSite struct{ Nom, Etat, Classe string }

// UnSeulNom : toutes les lignes parlent du domaine de la page ; la colonne
// « Domaine » ne dirait rien (SPEC § 567). Un sous-domaine suivi à part la garde.
func (d donneesDomaine) UnSeulNom() bool {
	return !slices.ContainsFunc(d.Changes, func(x changementDNS) bool { return x.Domaine != d.Nom }) &&
		!slices.ContainsFunc(d.Certs, func(x certificatPage) bool { return x.Domaine != d.Nom })
}

func (d *donneesDomaine) garder(nom string) {
	sien := func(x string) bool { return domaines.Principal(x) == nom }
	d.Lignes = slices.DeleteFunc(d.Lignes, func(x ligneDomainePage) bool { return !sien(x.Nom) })
	d.Changes = slices.DeleteFunc(d.Changes, func(x changementDNS) bool { return !sien(x.Domaine) })
	d.Mails.Domaines = slices.DeleteFunc(d.Mails.Domaines, func(x domaineMail) bool { return !sien(x.Nom) })
	d.Certs = slices.DeleteFunc(d.Certs, func(x certificatPage) bool { return !sien(x.Domaine) })
	d.CAA = slices.DeleteFunc(d.CAA, func(x ligneCAA) bool { return !sien(x.Domaine) })
}

func (c *Console) pageDomaine(q *req) {
	nom := strings.ToLower(q.r.PathValue("nom"))
	d := donneesDomaine{Nom: domaines.Principal(nom)}
	d.donneesDomaines = c.lireDomaines(q, d.Nom)
	ctx := q.r.Context()
	d.garder(d.Nom)
	if d.Nom == "" || len(d.Lignes) == 0 {
		c.rendreCode(q, http.StatusNotFound, "introuvable", "Domaine introuvable", "domaines", nil)
		return
	}
	if nom != d.Nom {
		http.Redirect(q.w, q.r, lienDomaine(nom), http.StatusSeeOther)
		return
	}
	d.L = d.Lignes[0] // le domaine lui-même s'il est suivi, sinon un de ses sous-domaines
	for _, l := range d.Lignes {
		if l.Nom == d.Nom {
			d.L = l
		}
	}
	d.SansDNS = len(d.Mails.Domaines) == 0
	d.Protections, d.Bilan = protectionsDe(d.Mails.Domaines, d.CAA)
	c.sitesDomaine(ctx, &d, q)
	jour := func(t time.Time) string { return t.In(fuseau.Load()).Format("02/01/2006") }
	for _, x := range d.domaines {
		if x.Nom != d.Nom {
			continue
		}
		if !x.Expire.IsZero() {
			d.ExpireLe = jour(x.Expire)
		}
		d.SansDate = !x.VerifieLe.IsZero() && (x.Expire.IsZero() || x.ALaMain)
		if x.Registre.Cree > 0 {
			d.CreeLe = jour(time.Unix(x.Registre.Cree, 0))
		}
	}
	d.Note = d.Notes[d.Nom]
	if d.Note.Prix > 0 {
		d.Prix = prixTexte(q.l, d.Note.Prix)
	}
	r, err := c.lireReglageEnergie(ctx)
	c.lectureRatee(ctx, "monnaie", err)
	d.Devise = r.Devise
	c.rendre(q, "domaine", d.Nom, "domaines", d)
}

// sitesDomaine : noms lus dans le DNS, avec les sondes qui les regardent.
func (c *Console) sitesDomaine(ctx context.Context, d *donneesDomaine, q *req) {
	par := map[string]*siteDomaine{}
	for _, m := range d.Mails.Domaines {
		d.EnTrop += m.EnTrop
		for h, x := range m.Hotes {
			par[h] = &siteDomaine{Nom: h, Hote: x, Lu: true}
		}
	}
	sondes, err := flotte.LireSondes(ctx, c.db)
	c.lectureRatee(ctx, "sondes", err)
	bonnes := map[string]float64{}
	if len(sondes) > 0 {
		es, err := c.instantParc(ctx, `min by (sonde) (last_over_time(mirador_sonde_succes[`+fenetreSondes+`]))`, q.t)
		c.lectureRatee(ctx, "domaines : sondes", err)
		for _, e := range es {
			bonnes[e.Etiquettes.Get("sonde")] = e.Valeur
		}
	}
	for _, s := range sondes {
		for _, h := range domaines.Hotes([]essais.Sonde{s}) {
			if domaines.Principal(h) != d.Nom {
				continue
			}
			if par[h] == nil {
				par[h] = &siteDomaine{Nom: h}
			}
			x := sondeSite{Nom: s.Nom}
			switch v, vu := bonnes[s.Nom]; {
			case s.Pause:
				x.Etat = "en pause"
			case !vu:
				x.Etat = "pas encore essayée"
			case v == 0:
				x.Etat, x.Classe = "en échec", "erreur"
			default:
				x.Etat, x.Classe = "répond", "ok"
			}
			par[h].Sondes = append(par[h].Sondes, x)
		}
	}
	machines := c.machinesParAdresse(ctx)
	for _, x := range par {
		var noms []string
		for _, a := range x.Adresses {
			for _, m := range machines[a] {
				if !slices.Contains(noms, m) {
					noms = append(noms, m)
				}
			}
		}
		x.Machines = nomsCourts(noms)
		d.Sites = append(d.Sites, *x)
	}
	// Le domaine d'abord, puis « www », puis le reste.
	rang := func(n string) int { return slices.Index([]string{"www." + d.Nom, d.Nom}, n) }
	slices.SortFunc(d.Sites, func(a, b siteDomaine) int {
		return cmp.Or(cmp.Compare(rang(b.Nom), rang(a.Nom)), cmp.Compare(a.Nom, b.Nom))
	})
}

// relireDomaines : « Relire maintenant ».
func (c *Console) relireDomaines(q *req) {
	c.opt.DNSPublic.Demander()
	if c.opt.Domaines != nil {
		c.opt.Domaines.Demander(true)
	}
	if c.opt.Certificats != nil {
		c.opt.Certificats.Demander()
	}
	vers := cheminDomaines
	if d := (champs{q}).texte("domaine"); d != "" {
		vers = lienDomaine(d)
	}
	c.retour(q, vers, nil, "relecture lancée : la page se met à jour toute seule, en une minute environ. Registres et certificats : dix minutes au moins entre deux lectures")
}

// postDomaineNote : prix, renouvellement, qui s'en occupe.
func (c *Console) postDomaineNote(q *req) {
	ctx, f := q.r.Context(), champs{q}
	nom := q.r.PathValue("nom")
	connu, err := c.domaineConnu(ctx, nom)
	if err != nil || !connu {
		c.retour(q, cheminDomaines, cmp.Or(err, errors.New("domaine inconnu")), "")
		return
	}
	vers := lienDomaine(nom) + "#note"
	n := domaines.Note{Nom: nom, Renouvellement: f.texte("domaine_renouvellement"), Responsable: f.texte("domaine_responsable"),
		Note: strings.ReplaceAll(f.texte("domaine_note"), "\r\n", "\n"), Expire: f.texte("domaine_expire"), Par: q.qui()}
	if n.Prix, err = centimes(f.texte("domaine_prix")); err == nil {
		err = n.Valider()
	}
	if err != nil {
		c.retour(q, vers, err, "")
		return
	}
	err = c.ecrireNote(ctx, n, q)
	c.oublierCompteurCyber()
	c.retour(q, vers, err, "note enregistrée")
}

func (c *Console) ecrireNote(ctx context.Context, n domaines.Note, q *req) error {
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // sans effet après Commit
	if err := domaines.EcrireNote(ctx, tx, n, q.t); err != nil {
		return err
	}
	if err := Auditer(ctx, tx, q.qui(), "domaine_note", n.Nom, "", "", q.ip.String(), q.t); err != nil {
		return err
	}
	return tx.Commit()
}

// domaineConnu : domaine principal que mirador suit.
func (c *Console) domaineConnu(ctx context.Context, nom string) (bool, error) {
	if nom == "" || domaines.Principal(nom) != nom {
		return false, nil
	}
	ds, err := domaines.Lister(ctx, c.db)
	if err != nil {
		return false, err
	}
	if slices.ContainsFunc(ds, func(d domaines.Domaine) bool { return d.Nom == nom }) || c.opt.DNSPublic == nil {
		return slices.ContainsFunc(ds, func(d domaines.Domaine) bool { return d.Nom == nom }), nil
	}
	l, _, err := c.opt.DNSPublic.Domaines(ctx)
	return slices.ContainsFunc(l, func(d string) bool { return domaines.Principal(d) == nom }), err
}

// centimes : « 12,50 » → 1250.
func centimes(s string) (int64, error) {
	s = strings.ReplaceAll(strings.Join(strings.Fields(s), ""), ",", ".")
	if s == "" {
		return 0, nil
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || !(v >= 0 && v <= 100_000) { // NaN compris
		return 0, errors.New("prix invalide : un nombre comme 12,50")
	}
	return int64(math.Round(v * 100)), nil
}

func prixTexte(lg i18n.Langue, centimes int64) string {
	s := fmt.Sprintf("%d.%02d", centimes/100, centimes%100)
	if lg == i18n.EN {
		return s
	}
	return strings.ReplaceAll(s, ".", ",")
}
