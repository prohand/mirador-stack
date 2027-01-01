// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"mirador-stack/internal/server/pangolin"
	"mirador-stack/internal/server/secrets"
)

// Page « Tunnels » (SPEC § 411) : sites des serveurs Pangolin, et leur
// réglage. Rien n'est demandé à Pangolin à l'affichage : le dernier état lu.

const cheminTunnels = "/tunnels"

type donneesTunnels struct {
	Serveurs []serveurTunnels
	Possible bool // encore de la place
	Eteinte  bool // éteinte par son interrupteur
	Ajout    formulaireTunnels
}

type serveurTunnels struct {
	pangolin.Etat
	Tunnels  []pangolin.Site // coupés d'abord
	Locaux   int             // sites servis par le serveur lui-même
	Ouverts  int
	NbCoupes int
	Lu       int64
	Form     formulaireTunnels
}

type formulaireTunnels struct {
	pangolin.Reglage
	Suite string // identifiants des champs : uniques dans la page
}

// rangTunnel : à regarder d'abord.
func rangTunnel(s pangolin.Site) int {
	switch {
	case s.Coupe():
		return 0
	case s.Attente:
		return 1
	case !s.EnLigne:
		return 2
	}
	return 3
}

func (c *Console) pageTunnels(q *req) {
	if c.opt.Pangolin == nil {
		c.fonctionAbsente(q, "tunnels")
		return
	}
	etats := c.opt.Pangolin.Tous()
	d := donneesTunnels{Possible: len(etats) < pangolin.MaxServeurs, Eteinte: c.opt.Pangolin.Eteint(), Ajout: formulaireTunnels{Suite: "0"}}
	for _, e := range etats {
		v := serveurTunnels{Etat: e, Ouverts: e.EnLignes(), NbCoupes: e.Coupes(), Form: formulaireTunnels{Reglage: e.Reglage, Suite: e.ID}}
		if !e.Le.IsZero() {
			v.Lu = e.Le.Unix()
		}
		for _, s := range e.Sites {
			if s.Tunnel() {
				v.Tunnels = append(v.Tunnels, s)
			} else {
				v.Locaux++
			}
		}
		slices.SortStableFunc(v.Tunnels, func(a, b pangolin.Site) int { return cmp.Compare(rangTunnel(a), rangTunnel(b)) })
		d.Serveurs = append(d.Serveurs, v)
	}
	c.rendre(q, "tunnels", "Tunnels", "tunnels", d)
}

// postTunnels : POST /tunnels.
func (c *Console) postTunnels(q *req) {
	if c.opt.Pangolin == nil {
		c.fonctionAbsente(q, "tunnels")
		return
	}
	f := champs{q}
	switch f.texte("action") {
	case "relire":
		c.opt.Pangolin.Demander()
		c.retour(q, cheminTunnels, nil, "lecture demandée : résultat dans quelques secondes")
	case "enregistrer":
		n, err := c.reglerTunnels(q, f)
		c.retour(q, cheminTunnels, err, q.Tf("serveur Pangolin enregistré : %d site(s)", n))
	case "eteindre", "allumer": // interrupteur en bas de la page (SPEC § 584)
		oui := f.texte("action") == "allumer"
		c.retour(q, cheminTunnels, c.appliquer(context.WithoutCancel(q.r.Context()), c.changerTunnels(q, oui)...), texteService(oui))
	case "retirer":
		err := c.changerPangolin(q, "pangolin_retire", f.texte("serveur"), func(l []pangolin.Reglage, i int) ([]pangolin.Reglage, error) {
			return slices.Delete(l, i, i+1), nil
		})
		if err == nil && c.opt.Pangolin.Regles() == 0 { // le prochain ajouté sera lu
			err = c.appliquer(context.WithoutCancel(q.r.Context()), c.changerTunnels(q, true)...)
		}
		c.retour(q, cheminTunnels, err, "serveur retiré, clé supprimée")
	default:
		c.retour(q, cheminTunnels, errors.New("action inconnue"), "")
	}
}

// changerPangolin : lit la liste, change le serveur id, l'écrit. id vide : i
// vaut -1 (ajout).
func (c *Console) changerPangolin(q *req, action, id string, f func([]pangolin.Reglage, int) ([]pangolin.Reglage, error)) error {
	c.muPangolin.Lock() // deux formulaires en même temps
	defer c.muPangolin.Unlock()
	ctx := q.r.Context()
	l, err := pangolin.LireReglages(ctx, c.db)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(l, func(r pangolin.Reglage) bool { return r.ID == id })
	if i < 0 && (id != "" || action != "pangolin_regle") {
		return errors.New("serveur introuvable : recharger la page")
	}
	objet := ""
	if i >= 0 {
		objet = l[i].Nom + " · " + l[i].Adresse + " · " + l[i].Org
	}
	if l, err = f(l, i); err != nil {
		return err
	}
	if i < 0 {
		x := l[len(l)-1]
		objet = x.Nom + " · " + x.Adresse + " · " + x.Org
	}
	b, err := json.Marshal(l) // #nosec G117 -- clés chiffrées
	if err != nil {
		return err
	}
	if err := c.ecrireReglageAudite(ctx, pangolin.CleReglage, string(b), action, objet, q); err != nil {
		return err
	}
	return c.opt.Pangolin.Synchroniser(context.WithoutCancel(ctx))
}

// changerTunnels : interrupteur des tunnels. Éteints, les
// serveurs et leur clé sont gardés, mais plus rien n'est lu.
func (c *Console) changerTunnels(q *req, oui bool) []reglageChange {
	if oui != c.opt.Pangolin.Eteint() {
		return nil // déjà fait
	}
	val, action := "1", "pangolin_eteint"
	if oui {
		val, action = "", "pangolin_allume"
	}
	ctx := context.WithoutCancel(q.r.Context())
	return []reglageChange{{
		ecrire: func(tx *sql.Tx) error {
			return ecrireReglageAuditTx(ctx, tx, pangolin.CleEteint, val, q.qui(), action, "", q.t)
		},
		suite: func() error {
			if err := c.opt.Pangolin.Synchroniser(ctx); err != nil {
				return err
			}
			c.opt.Pangolin.Demander()
			return nil
		}}}
}

func (c *Console) reglerTunnels(q *req, f champs) (sites int, err error) {
	ctx := q.r.Context()
	l, err := pangolin.LireReglages(ctx, c.db)
	if err != nil {
		return 0, err
	}
	var avant pangolin.Reglage
	if id := f.texte("serveur"); id != "" {
		i := slices.IndexFunc(l, func(r pangolin.Reglage) bool { return r.ID == id })
		if i < 0 {
			return 0, errors.New("serveur introuvable : recharger la page")
		}
		avant = l[i]
	}
	n := avant
	if n.Adresse, err = pangolin.Adresse(f.texte("adresse")); err != nil {
		return 0, err
	}
	if n.Org, err = pangolin.Organisation(f.texte("org")); err != nil {
		return 0, err
	}
	if n.Nom = f.texte("nom"); n.Nom == "" {
		n.Nom = strings.TrimPrefix(n.Adresse, "https://")
	}
	if len([]rune(n.Nom)) > 60 || strings.ContainsFunc(n.Nom, func(r rune) bool { return r < ' ' }) {
		return 0, errors.New("nom : 60 caractères au plus")
	}
	cle := f.texte("cle_api")
	neuve := cle != ""
	switch {
	case neuve:
		if len(cle) > 500 || strings.ContainsFunc(cle, func(r rune) bool { return r <= ' ' || r > '~' }) {
			return 0, errors.New("clé de l'API : à coller telle que Pangolin la montre, sans espace")
		}
	case avant.Cle == "":
		return 0, errors.New("clé de l'API à saisir")
	case n.Adresse != avant.Adresse: // sinon elle partirait chez un autre
		return 0, errors.New("adresse changée : saisir aussi la clé de l'API")
	default:
		if cle, err = secrets.Dechiffrer(c.opt.Cle, pangolin.UsageCle(avant.ID), avant.Cle); err != nil {
			return 0, errors.New("clé de l'API illisible : la saisir à nouveau")
		}
	}
	essai, fin := context.WithTimeout(ctx, 20*time.Second)
	defer fin()
	if sites, err = c.opt.Pangolin.Essayer(essai, n, cle); err != nil {
		return 0, err
	}
	err = c.changerPangolin(q, "pangolin_regle", avant.ID, func(l []pangolin.Reglage, i int) ([]pangolin.Reglage, error) {
		for j, r := range l {
			switch {
			case j == i:
			case r.Adresse == n.Adresse && r.Org == n.Org:
				return nil, errors.New("cette organisation est déjà suivie")
			case strings.EqualFold(r.Nom, n.Nom):
				return nil, errors.New("nom déjà pris par un autre serveur")
			}
		}
		if i < 0 {
			if len(l) >= pangolin.MaxServeurs {
				return nil, errors.New("cinq serveurs au plus")
			}
			n.ID = pangolin.NouvelID(l)
		} else {
			if l[i].Adresse != avant.Adresse { // l'essai a pris du temps
				return nil, errors.New("serveur changé entre-temps : recharger la page")
			}
			n.Cle = l[i].Cle
		}
		if neuve {
			var err error
			if n.Cle, err = secrets.Chiffrer(c.opt.Cle, pangolin.UsageCle(n.ID), cle); err != nil {
				return nil, err
			}
		}
		if i < 0 {
			return append(l, n), nil
		}
		l[i] = n
		return l, nil
	})
	if err != nil {
		return 0, err
	}
	c.opt.Pangolin.Demander()
	return sites, nil
}

// cartesTunnels : page Intégrations.
func (c *Console) cartesTunnels(q *req) (l []carteIntegration) {
	if c.opt.Pangolin == nil {
		return nil
	}
	etats := c.opt.Pangolin.Etats()
	if len(etats) == 0 {
		return []carteIntegration{carteEteinte(q, carteIntegration{Cle: "pangolin", Nom: "Pangolin", Icone: "globe", Teinte: "gris", Lien: cheminTunnels, Couverte: true,
			Detail: q.T("état des tunnels vers vos sites")}, c.opt.Pangolin.Eteint(), cheminTunnels)}
	}
	for i, e := range etats {
		k := carteIntegration{Cle: "pangolin", Nom: "Pangolin", Icone: "globe", Teinte: "bleu", Lien: cheminTunnels + "#serveur-" + e.ID, Regler: cheminTunnels + "#regler-" + e.ID, Couverte: true, Etat: "ok"}
		if i > 0 {
			k.Cle += "-" + e.ID
		}
		if len(etats) > 1 {
			k.Nom += " · " + e.Nom
		}
		if e.Erreur != "" {
			k.Etat, k.Cause = "erreur", q.T(e.Erreur)
		} else {
			k.Detail = accorderTexteL(q.l, q.Tf("%d tunnel(s) ouvert(s) · %d coupé(s)", e.EnLignes(), e.Coupes()))
		}
		if !e.Le.IsZero() {
			k.Pied = q.Tf("dernière lecture %s", depuisLisible(q, e.Le, q.t))
		}
		l = append(l, k)
	}
	return l
}
