// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/geoip"
	"mirador-stack/internal/server/ingestion"
)

// Onglet « Liste de blocage » (Flux bloqués, SPEC § 323) : où en
// est la mise en place, qui lit la liste, ce qui est publié et protégé.

// lireExclus : « Jamais bloquées », une ou plusieurs adresses par ligne ; ce
// qui suit un « # » est une note. Toutes les lignes fausses sont dites.
func lireExclus(texte string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	var fausses []string
	for i, ligne := range strings.Split(texte, "\n") {
		adresses, _, _ := strings.Cut(ligne, "#")
		p, err := ingestion.LireIPs(adresses)
		if err != nil {
			fausses = append(fausses, fmt.Sprintf("%d (%.60s)", i+1, strings.TrimSpace(adresses)))
			continue
		}
		out = append(out, p...)
	}
	switch n := len(fausses); {
	case n > 5:
		return nil, fmt.Errorf("adresses jamais bloquées, lignes à corriger : %s… (%d en tout)", strings.Join(fausses[:5], ", "), n)
	case n > 0:
		return nil, fmt.Errorf("adresses jamais bloquées, lignes à corriger : %s", strings.Join(fausses, ", "))
	}
	return out, nil
}

// vueBlocage : la carte.
type vueBlocage struct {
	R              ReglageBlocage
	Nb, Ecartees   int
	Base           string // début de l'adresse de lecture
	ParAgents      bool   // Base est l'adresse des agents (SPEC § 324)
	Erreur         bool   // liste pas calculable en ce moment
	Etapes         []etapeCert
	Lecteurs       []lecteurVu
	Publiees       []publieeVue
	Proposees      []adresseProposee // à confirmer
	Plages         []plageProposee   // à confirmer (SPEC § 325)
	NbPlages       int               // publiées
	NbUtilisateurs int               // adresses publiées, sur le réseau d'un de vos utilisateurs
	NbTout         int               // adresses et plages publiées
	Reseaux        etatReseaux       // base des hébergeurs (SPEC § 327)
	Protegees      []protegeeVue
	// SPEC § 328.
	Groupes               []groupeBlocage // à confirmer, par hébergeur
	Simple                bool            // liste simple demandée
	SSH                   bool            // au moins une adresse vue en SSH : colonne montrée
	Mail                  bool            // de même pour la messagerie (SPEC § 485)
	Utilisateurs          bool            // au moins un réseau d'utilisateur : case à cocher
	Recherche             *rechercheBlocage
	Jours                 []barreJour
	JoursTotal, JoursHaut int
	Anciens               int        // scripts à remettre à jour
	Hetrix                etatHetrix // SPEC § 329
	// Chiffres du haut de la page (SPEC § 455).
	NbAttente       int  // adresses et plages à confirmer
	AttentePlus     bool // liste des adresses coupée à 100
	AJour, EnRetard int  // lecteurs
}

// publieeVue : une adresse publiée. Par vide : publiée sans confirmation.
type publieeVue struct {
	IP, Pays, Par string
	Boite         string // réseau d'un utilisateur (administrateurs, SPEC § 486)
	Jusqu         int64
	Toujours      bool
	Reseau        geoip.Reseau
}

// protegeeVue : adresses d'une machine, protégées sans rien régler.
type protegeeVue struct{ Nom, Adresses string }

const maxPublieesVues = 500

func (c *Console) vueBlocageFlux(q *req, d *donneesFlux) {
	ctx := q.r.Context()
	r := c.lireBlocage(ctx)
	v := &vueBlocage{R: r, Hetrix: c.etatHetrix(ctx)}
	v.Base, v.ParAgents = c.baseBlocage(q)
	d.Blocage = v
	if !r.Actif {
		v.Etapes = etapesBlocage(r, nil)
		return
	}
	l, err := c.listeBlocage(ctx, q.t)
	v.Erreur = err != nil // détail déjà au journal
	v.Nb, v.Ecartees = len(l.Publiees), l.Ecartees
	for _, x := range l.Proposees {
		x.Pays, x.Deja = paysDeTexte(c, x.IP), r.Passees[x.IP].N
		v.Proposees = append(v.Proposees, x)
	}
	for _, x := range l.PlagesProposees {
		x.Pays, x.Deja = paysDeTexte(c, x.Exemples[0]), r.Passees[x.Plage].N
		v.Plages = append(v.Plages, x)
	}
	v.NbPlages, v.NbTout = len(l.Plages), len(l.Plages)+v.Nb
	// Bloquées par erreur ? Un de vos utilisateurs est sur ce réseau.
	var boites map[string]string
	if q.admin() {
		tout := slices.Clone(l.Publiees)
		for _, p := range l.Plages {
			tout = append(tout, p.String())
		}
		boites, err = c.reseauxUtilisateurs(ctx, tout)
		c.lectureRatee(ctx, "liste de blocage : utilisateurs", err)
	}
	v.NbUtilisateurs = len(boites)
	for _, p := range l.Plages {
		i := slices.IndexFunc(r.Plages, func(a AjoutBlocage) bool { return a.IP == p.String() })
		if i >= 0 {
			v.Publiees = append(v.Publiees, publieeVue{IP: p.String(), Pays: paysDeTexte(c, p.Addr().String()), Boite: boites[p.String()], Par: r.Plages[i].Par, Jusqu: r.Plages[i].Jusqu, Toujours: r.Plages[i].Jusqu >= toujoursBlocage})
		}
	}
	ajouts := map[string]AjoutBlocage{}
	for _, a := range r.Ajouts {
		if ip, err := netip.ParseAddr(a.IP); err == nil && a.Jusqu > q.t.Unix() {
			ajouts[ip.Unmap().String()] = a
		}
	}
	for _, ip := range l.Publiees {
		if len(v.Publiees) >= maxPublieesVues && boites[ip] == "" {
			continue
		}
		a := ajouts[ip]
		v.Publiees = append(v.Publiees, publieeVue{IP: ip, Pays: paysDeTexte(c, ip), Boite: boites[ip], Par: a.Par, Jusqu: a.Jusqu, Toujours: a.Jusqu >= toujoursBlocage})
	}
	slices.SortStableFunc(v.Publiees, func(a, b publieeVue) int { return cmp.Compare(b2i(b.Boite != ""), b2i(a.Boite != "")) })
	v.Recherche = c.chercherBlocage(ctx, q, r, l, q.r.URL.Query().Get("adresse"))
	c.nommerReseaux(v)
	if q.admin() && len(v.Proposees) > 0 {
		reussies := c.sshReussies(ctx)
		for i := range v.Proposees {
			if a, err := netip.ParseAddr(v.Proposees[i].IP); err == nil {
				v.Proposees[i].Reussie = reussies[a]
			}
		}
	}
	v.SSH = slices.ContainsFunc(v.Proposees, func(x adresseProposee) bool { return x.SSH > 0 }) ||
		slices.ContainsFunc(v.Plages, func(x plageProposee) bool { return x.SSH > 0 })
	v.Mail = slices.ContainsFunc(v.Proposees, func(x adresseProposee) bool { return x.Mail > 0 }) ||
		slices.ContainsFunc(v.Plages, func(x plageProposee) bool { return x.Mail > 0 })
	v.Utilisateurs = slices.ContainsFunc(v.Proposees, func(x adresseProposee) bool { return x.Boite != "" })
	v.Simple = q.r.URL.Query().Get("liste") == "simple"
	v.NbAttente, v.AttentePlus = len(v.Proposees)+len(v.Plages), len(v.Proposees) >= maxProposees
	partsBlocage(v.Proposees, func(x *adresseProposee) (int, *int) { return x.N, &x.Part })
	partsBlocage(v.Plages, func(x *plageProposee) (int, *int) { return x.N, &x.Part })
	v.Groupes = grouperParReseau(v.Proposees)
	partsBlocage(v.Groupes, func(x *groupeBlocage) (int, *int) { return x.N, &x.Part })
	if !q.admin() {
		return // qui lit la liste et les adresses des machines : admins seulement
	}
	machines, err := c.adressesMachines(ctx)
	if err != nil {
		c.journal.Warn("liste de blocage : adresses des machines", "erreur", err)
	}
	v.Lecteurs = c.lecteursVus(ctx, machines, q.t)
	v.Jours, v.JoursTotal, v.JoursHaut = c.bilanJours(ctx, q.t)
	for _, x := range v.Lecteurs {
		if x.Ancien {
			v.Anciens++
		}
		if x.Retard {
			v.EnRetard++
		} else {
			v.AJour++
		}
	}
	for _, m := range machines {
		if a := m.Prefixe.Addr(); a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() {
			continue // LAN : jamais bloqué, inutile de le montrer
		}
		texte := m.Prefixe.String()
		if m.Prefixe.IsSingleIP() {
			texte = m.Prefixe.Addr().String()
		}
		if n := len(v.Protegees); n > 0 && v.Protegees[n-1].Nom == m.Nom {
			if !strings.Contains(v.Protegees[n-1].Adresses+", ", texte+", ") {
				v.Protegees[n-1].Adresses += ", " + texte
			}
			continue
		}
		v.Protegees = append(v.Protegees, protegeeVue{Nom: m.Nom, Adresses: texte})
	}
	v.Etapes = etapesBlocage(r, v.Lecteurs)
}

// etapesBlocage : mise en place, montrée tant qu'il reste une étape.
func etapesBlocage(r ReglageBlocage, lecteurs []lecteurVu) []etapeCert {
	if r.Actif && r.Jeton != "" && len(lecteurs) > 0 {
		return nil
	}
	e := []etapeCert{
		{Titre: "Publier la liste", Etat: "fait"},
		{Titre: "Créer l'adresse de lecture", Etat: "fait"},
		{Titre: "La faire lire par OPNsense ou un VPS", Etat: "avenir"},
	}
	switch {
	case !r.Actif:
		e[0].Etat, e[0].Detail = "encours", "Cocher « Publier la liste » dans les réglages, puis enregistrer."
		e[1].Etat = "avenir"
	case r.Jeton == "":
		e[1].Etat, e[1].Detail = "encours", "Bouton « Créer l'adresse de lecture ». Elle est montrée une seule fois."
	default:
		e[2].Etat, e[2].Detail = "encours", "Aucune lecture depuis le démarrage du serveur. Voir « Comment l'utiliser »."
	}
	return e
}

// protegerBlocage : « C'est à moi » : les adresses cochées passent dans
// « Jamais bloquées », avec le nom de la machine qui les annonce s'il y en a un.
func (c *Console) protegerBlocage(ctx context.Context, q *req, r ReglageBlocage, ips []string) error {
	if len(ips) == 0 || len(ips) > maxProposees+maxPlagesVues {
		return errors.New("cocher les adresses à protéger (100 au plus)")
	}
	garde, err := c.jamaisBloquees(ctx, r, q.t)
	if err != nil {
		return err
	}
	deja, err := lireExclus(r.Exclus)
	if err != nil {
		return err
	}
	lignes := strings.TrimSpace(r.Exclus)
	for _, ip := range ips {
		// Une adresse entière, ou une plage proposée (SPEC § 325).
		p, err := lirePlage(ip)
		if err != nil {
			a, err := netip.ParseAddr(strings.TrimSpace(ip))
			if err != nil || a.Zone() != "" {
				return errors.New("adresse IP entière attendue")
			}
			a = a.Unmap()
			p = netip.PrefixFrom(a, a.BitLen())
		}
		if slices.ContainsFunc(deja, func(d netip.Prefix) bool { return d.Bits() <= p.Bits() && d.Contains(p.Addr()) }) {
			continue
		}
		deja = append(deja, p)
		if !p.IsSingleIP() {
			lignes += "\n" + p.String()
			continue
		}
		lignes += "\n" + p.Addr().String()
		if m := garde.annoncees[p.Addr()]; m != "" {
			lignes += " # " + m
		}
	}
	r.Exclus = strings.TrimSpace(lignes)
	return c.ecrireBlocage(ctx, r, q.qui(), "blocage_protection", q.ip.String(), q.t)
}

// adresseConnue : adresse d'où une machine parle au serveur.
type adresseConnue struct {
	Nom     string
	Prefixe netip.Prefix
}

// baseBlocage : début de l'adresse de lecture. L'adresse des agents si elle
// est réglée (Réglages › Interface) : les VPS la joignent déjà, et rien n'est
// à ouvrir sur l'interface. Sinon, l'interface.
func (c *Console) baseBlocage(q *req) (base string, parAgents bool) {
	if a := strings.TrimRight(lireInterface(q.r.Context(), c.db).Ingestion, "/"); strings.HasPrefix(a, "https://") {
		return a + "/api/agent", true
	}
	c.adressesMirador.noter(q.r.Host) // jamais bloquée (SPEC § 625)
	return "https://" + q.r.Host, false
}

// nommerReseaux : hébergeur ou fournisseur d'accès de chaque adresse montrée
// (SPEC § 326), pour savoir si bloquer toute une plage est risqué.
func (c *Console) nommerReseaux(v *vueBlocage) {
	v.Reseaux = c.etatReseaux()
	if !v.Reseaux.Prete {
		return
	}
	adresse := func(s string) netip.Addr {
		if p, err := netip.ParsePrefix(s); err == nil {
			return p.Addr()
		}
		a, _ := netip.ParseAddr(s)
		return a.Unmap()
	}
	var ips []netip.Addr
	for _, x := range v.Plages {
		ips = append(ips, adresse(x.Exemples[0]))
	}
	for _, x := range v.Proposees {
		ips = append(ips, adresse(x.IP))
	}
	for _, x := range v.Publiees {
		ips = append(ips, adresse(x.IP))
	}
	if len(ips) == 0 {
		return
	}
	noms := c.opt.Reseaux.NomsReseaux(ips)
	for i := range v.Plages {
		v.Plages[i].Reseau = noms[adresse(v.Plages[i].Exemples[0])]
	}
	for i := range v.Proposees {
		v.Proposees[i].Reseau = noms[adresse(v.Proposees[i].IP)]
	}
	for i := range v.Publiees {
		v.Publiees[i].Reseau = noms[adresse(v.Publiees[i].IP)]
	}
}

// etatReseaux : pourquoi les hébergeurs sont montrés, ou pas (SPEC § 327).
type etatReseaux struct {
	Prete, Coupee, Attente bool
	Erreur                 string
}

func (c *Console) etatReseaux() (e etatReseaux) {
	switch {
	case c.opt.Reseaux == nil || !c.lireBlocage(context.Background()).Actif:
		return e
	case !c.GeoIPActive():
		e.Coupee = true
		return e
	}
	_, _, e.Erreur = c.opt.Reseaux.Etat()
	e.Prete = c.opt.Reseaux.Taille() > 0
	e.Attente = !e.Prete && e.Erreur == ""
	return e
}

// demanderGeoIP : les bases DB-IP utiles, téléchargées dans la minute.
func (c *Console) demanderGeoIP() {
	if c.opt.GeoIP != nil {
		c.opt.GeoIP.Demander()
	}
	if c.opt.Reseaux != nil && c.ReseauxActifs() {
		c.opt.Reseaux.Demander()
	}
}

// ReseauxActifs : base des noms de réseaux utile (liste publiée, et bases
// DB-IP permises par le réglage GéoIP).
func (c *Console) ReseauxActifs() bool {
	return c.GeoIPActive() && c.lireBlocage(context.Background()).Actif
}

// enAttente : adresses et plages à confirmer d'après la dernière liste
// calculée, sans la recalculer. Vide : rien, ou pas encore calculée.
func (k *cacheBlocage) enAttente() string {
	k.mu.Lock()
	defer k.mu.Unlock()
	n := len(k.liste.Proposees) + len(k.liste.PlagesProposees)
	switch {
	case !k.bonne || n == 0:
		return ""
	case n >= maxProposees:
		return fmt.Sprintf("%d+", maxProposees)
	}
	return strconv.Itoa(n)
}

// ligneResumeBlocage : résumé de la semaine.
func (c *Console) ligneResumeBlocage(ctx context.Context, fin time.Time, l i18n.Langue) string {
	r := c.lireBlocage(ctx)
	if !r.Actif {
		return ""
	}
	liste, err := c.listeBlocage(ctx, fin)
	if err != nil {
		return ""
	}
	texte := i18n.Tf(l, "🛡️ Liste de blocage : %d publiée(s), %d à confirmer", len(liste.Publiees)+len(liste.Plages), len(liste.Proposees)+len(liste.PlagesProposees))
	paquets := 0
	for _, x := range c.lecteursVus(ctx, nil, fin) {
		paquets += x.Paquets
	}
	if paquets > 0 {
		texte += i18n.Tf(l, ", %d paquets bloqués par vos VPS", paquets)
	}
	return texte
}
