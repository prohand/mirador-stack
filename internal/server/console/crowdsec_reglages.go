// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/server/crowdsec"
)

// Réglages de la page CrowdSec (SPEC § 504, § 505) : un ou plusieurs CrowdSec,
// chacun essayé avant d'être gardé.

// formCS : le formulaire d'un CrowdSec, sans son mot de passe.
type formCS struct {
	crowdsec.Reglage
	Mesures   string // une adresse par ligne
	Erreur    string
	Plusieurs bool // il y en a d'autres : dire lequel
}

var errTropMesures = errors.New("mesures : vingt adresses au plus, tous CrowdSec réunis")

func (c *Console) formsCrowdsec(q *req, d *donneesCrowdsec) error {
	k, err := crowdsec.LireConfig(q.r.Context(), c.db)
	if err != nil {
		return err
	}
	for _, r := range k.Serveurs {
		r.MotDePasse = ""
		f := formCS{Reglage: r, Mesures: strings.Join(r.Mesures, "\n"), Plusieurs: len(k.Serveurs) > 1}
		if i := slices.IndexFunc(d.Etats, func(e etatCS) bool { return e.ID == r.ID }); i >= 0 {
			f.Erreur = d.Etats[i].Erreur
		}
		d.Forms = append(d.Forms, f)
	}
	if len(k.Serveurs) < crowdsec.MaxServeurs {
		d.Ajout = &formCS{}
	}
	return nil
}

// adressesMesures : une par ligne.
func adressesMesures(texte string, prive bool) (l []string, err error) {
	for _, x := range strings.Fields(texte) {
		a, err := crowdsec.AdresseMesures(x, prive)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(l, a) {
			l = append(l, a)
		}
	}
	if len(l) > crowdsec.MaxMesures {
		return nil, errTropMesures
	}
	return l, nil
}

func (c *Console) reglerCrowdsec(q *req, f champs) (n int, err error) {
	c.muCrowdsec.Lock() // deux formulaires en même temps
	defer c.muCrowdsec.Unlock()
	ctx, s := q.r.Context(), c.opt.Crowdsec
	k, err := crowdsec.LireConfig(ctx, c.db)
	if err != nil {
		return 0, err
	}
	id, _ := strconv.ParseInt(f.texte("serveur"), 10, 64)
	var avant crowdsec.Reglage
	if id > 0 {
		r := k.Un(id)
		if r == nil {
			return 0, errors.New("CrowdSec inconnu") //nolint:staticcheck // nom propre
		}
		avant = *r
	} else if len(k.Serveurs) >= crowdsec.MaxServeurs {
		return 0, errors.New("dix CrowdSec au plus")
	}
	x := crowdsec.Reglage{ID: id, Nom: f.texte("nom"), Compte: f.texte("compte"), Prive: f.coche("prive")}
	if x.Adresse, err = crowdsec.Adresse(f.texte("adresse"), x.Prive); err != nil {
		return 0, err
	}
	if x.Compte == "" || len(x.Compte) > 128 || strings.ContainsFunc(x.Compte, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return 0, errors.New("compte : le nom donné à « cscli machines add », sans espace")
	}
	if len([]rune(x.Nom)) > 40 || strings.ContainsFunc(x.Nom, func(r rune) bool { return r < ' ' }) {
		return 0, errors.New("nom : 40 caractères au plus")
	}
	if x.Mesures, err = adressesMesures(q.r.PostFormValue("mesures"), x.Prive); err != nil {
		return 0, err
	}
	pages := len(x.Mesures)
	for _, r := range k.Serveurs {
		if r.ID == id {
			continue
		}
		if pages += len(r.Mesures); pages > crowdsec.MaxMesures {
			return 0, errTropMesures
		}
		if r.Adresse == x.Adresse {
			return 0, errors.New("ce CrowdSec est déjà suivi")
		}
		if r.Titre() == x.Titre() { // les alertes de mirador les distinguent par leur nom
			return 0, errors.New("un autre CrowdSec porte déjà ce nom : lui en donner un autre")
		}
	}
	mdp := q.r.PostFormValue("mdp")
	switch {
	case len(mdp) > 200:
		return 0, errors.New("mot de passe : 200 caractères au plus")
	case mdp != "":
	case avant.MotDePasse == "":
		return 0, errors.New("mot de passe à saisir")
	case x.Adresse != avant.Adresse || x.Compte != avant.Compte: // sinon il partirait chez un autre
		return 0, errors.New("adresse ou compte changé : saisir aussi le mot de passe")
	default:
		if mdp, err = crowdsec.Dechiffrer(c.opt.Cle, avant.MotDePasse); err != nil {
			return 0, errors.New("mot de passe illisible : le saisir à nouveau")
		}
	}
	if err := c.verifierCode(q); err != nil {
		return 0, err
	}
	essai, fin := context.WithTimeout(ctx, 30*time.Second)
	defer fin()
	if n, err = s.Essayer(essai, x, mdp); err != nil {
		return 0, err
	}
	if x.MotDePasse, err = crowdsec.Chiffrer(c.opt.Cle, mdp); err != nil {
		return 0, err
	}
	if id > 0 {
		*k.Un(id) = x
	} else {
		k.Dernier++
		x.ID = k.Dernier
		k.Serveurs = append(k.Serveurs, x)
	}
	if err := c.garderCrowdsec(ctx, q, k, "crowdsec_regle", x); err != nil {
		return 0, err
	}
	if err := s.Synchroniser(context.WithoutCancel(ctx)); err != nil {
		return 0, err
	}
	s.Demander()
	return n, nil
}

func (c *Console) garderCrowdsec(ctx context.Context, q *req, k crowdsec.Config, action string, x crowdsec.Reglage) error {
	b, err := json.Marshal(k) // #nosec G117 -- mots de passe chiffrés
	if err != nil {
		return err
	}
	return c.ecrireReglageAudite(ctx, crowdsec.CleReglage, string(b), action, x.Titre()+" · "+x.Adresse+" · "+x.Compte, q)
}

func (c *Console) retirerCrowdsec(q *req, f champs) error {
	c.muCrowdsec.Lock()
	defer c.muCrowdsec.Unlock()
	ctx := context.WithoutCancel(q.r.Context())
	k, err := crowdsec.LireConfig(ctx, c.db)
	if err != nil {
		return err
	}
	id, _ := strconv.ParseInt(f.texte("serveur"), 10, 64)
	r := k.Un(id)
	if r == nil {
		return errors.New("CrowdSec inconnu") //nolint:staticcheck // nom propre
	}
	avant := *r
	// « Dernier » reste : ce numéro n'est jamais redonné à un autre.
	k.Serveurs = slices.DeleteFunc(k.Serveurs, func(r crowdsec.Reglage) bool { return r.ID == id })
	if err := c.garderCrowdsec(ctx, q, k, "crowdsec_retire", avant); err != nil {
		return err
	}
	if len(k.Serveurs) == 0 { // sinon le prochain ajouté resterait éteint
		if err := c.basculerCrowdsec(q, true); err != nil {
			return err
		}
	}
	return c.opt.Crowdsec.Retirer(ctx, id)
}
