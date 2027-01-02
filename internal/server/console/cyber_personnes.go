// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/server/messagerie"
)

// Page « Cybersécurité », onglet « Personnes » (SPEC § 404) : tout ce qu'une
// personne peut ouvrir (comptes, clés SSH, mirador), pour ne rien oublier le
// jour de son départ. mirador ne retire rien lui-même : il montre ce qui
// reste, et le vérifie tout seul.

const (
	clePersonnes  = "cyber.personnes"
	maxPersonnes  = 200
	maxLiens      = 30 // comptes ou clés d'une personne
	maxComptesNus = 60 // comptes proposés
	maxBoitesVues = 500
	vuePersonnesU = "/cybersecurity?vue=personnes"
	// Un accès retiré disparaît en un quart d'heure ; une machine muette est
	// dite « pas vérifiée », jamais « fermée ».
	exprComptesLocaux = `max by (instance, compte, etat) (last_over_time(mirador_compte_local_info[20m]))`
	exprClesPersonnes = `max by (instance, compte, empreinte) (last_over_time(mirador_cle_ssh_info[20m]))`
)

// Personne : ce qu'un administrateur a écrit.
type Personne struct {
	ID      string   `json:"id"`
	Nom     string   `json:"nom"`
	Comptes []string `json:"comptes,omitempty"` // comptes Linux à elle
	Cles    []string `json:"cles,omitempty"`    // empreintes
	Mirador string   `json:"mirador,omitempty"`
	Boites  []string `json:"boites,omitempty"` // boîtes mail (SPEC § 487)
	Depart  int64    `json:"depart,omitempty"` // 0 : toujours là
	Prevu   string   `json:"prevu,omitempty"`  // dernier jour, AAAA-MM-JJ (SPEC § 488)
}

// accesPersonne : une porte encore ouverte, ou déjà fermée (Bloque).
type accesPersonne struct {
	Machine, Compte string
	Compte1         bool     // compte à elle (sinon : compte partagé, ouvert par sa clé)
	Cles            []string // noms ou débuts d'empreinte
	Admin           bool
	SansMdp         bool // sudo sans mot de passe
	Bloque          bool
	NonVerifie      bool   // machine muette, ou assistant root qui ne lit plus : dernier état connu
	Autre           string // compte de cette autre personne
	Derniere        string // dernière connexion SSH
}

// Commande : pour fermer le compte (vide : nom inattendu, ou compte partagé).
func (a accesPersonne) Commande() string {
	if !a.Compte1 || a.Bloque || !reCompteLinux.MatchString(a.Compte) {
		return ""
	}
	return "sudo usermod -L -e 1 " + a.Compte
}

// CommandeCle : montre les clés du compte et leur empreinte.
func (a accesPersonne) CommandeCle() string {
	if len(a.Cles) == 0 || !reCompteLinux.MatchString(a.Compte) {
		return ""
	}
	return "sudo ssh-keygen -lf ~" + a.Compte + "/.ssh/authorized_keys"
}

// Tous : clé posée pour tous les comptes de la machine.
func (a accesPersonne) Tous() bool { return a.Compte == "*" }

var reCompteLinux = regexp.MustCompile(`^[a-z_][a-z0-9_.-]{0,60}$`)

type compteMirador struct {
	Nom, Role string
	Actif     bool
}

// boitePersonne : une boîte mail, ouverte ou non.
type boitePersonne struct {
	Adresse, Serveur string
	Lien             string // page du serveur de messagerie
	Ouverte          bool
	Absente          bool // supprimée du serveur
	SansLogin        bool // connexion interdite, mais la boîte reçoit encore
	NonVerifie       bool // liste des boîtes pas lue
}

type lignePersonne struct {
	Personne
	Courrier  []boitePersonne
	Acces     []accesPersonne
	Ouverts   int // accès ouverts, mirador compris
	Mirador1  *compteMirador
	NomsCles  []string
	Partagees int // comptes partagés ouverts par ses clés
	// Seulement sur sa page (SPEC § 489).
	Copies        []copieMail
	Alias         []aliasPersonne
	TransfertsLus bool // toutes ses boîtes sont sur un mailcow
}

// copieMail : une règle de tri d'une de ses boîtes envoie dehors.
type copieMail struct {
	messagerie.Transfert
	Lien   string
	Encore bool // une copie est partie après son départ
}

// aliasPersonne : une autre adresse livrée dans une de ses boîtes.
type aliasPersonne struct {
	Adresse, Lien string
	Seule         bool // personne d'autre ne la reçoit
}

// lireCourrier : ce qui sort de ses boîtes, et ce qui y arrive sous un autre
// nom.
func (c *Console) lireCourrier(ctx context.Context, l *lignePersonne, t time.Time) {
	if c.opt.Messagerie == nil || len(l.Boites) == 0 {
		return
	}
	reglages, err := messagerie.LireReglages(ctx, c.db)
	c.lectureRatee(ctx, "cybersécurité : serveurs de messagerie", err)
	mailcow := map[string]bool{}
	for _, r := range reglages {
		mailcow[r.ID] = r.Genre != messagerie.Stalwart
	}
	siennes, lues := map[string]bool{}, 0
	for _, a := range l.Boites {
		siennes[strings.ToLower(a)] = true
	}
	for _, s := range c.opt.Messagerie.Liste() {
		e := s.Etat()
		lien := func(vue, ancre string) string {
			return cheminMail + "?" + url.Values{"serveur": {s.ID}, "vue": {vue}}.Encode() + ancre
		}
		for _, b := range e.Boites {
			if mailcow[s.ID] && siennes[strings.ToLower(b.Adresse)] {
				lues++
			}
		}
		for a := range siennes {
			x, err := s.TransfertsDe(ctx, a, t.AddDate(0, 0, -90))
			c.lectureRatee(ctx, "cybersécurité : transferts de mails", err)
			for _, y := range x {
				l.Copies = append(l.Copies, copieMail{y, lien("protection", "#transferts"), l.Depart > 0 && y.Dernier > l.Depart})
			}
		}
		for _, a := range e.Alias {
			if a.Actif && !siennes[a.Adresse] && slices.ContainsFunc(a.Vers, func(v string) bool { return siennes[strings.ToLower(v)] }) {
				l.Alias = append(l.Alias, aliasPersonne{a.Adresse, lien("boites", "#alias"), !slices.ContainsFunc(a.Vers, func(v string) bool { return !siennes[strings.ToLower(v)] })})
			}
		}
	}
	l.TransfertsLus = lues >= len(siennes)
	slices.SortFunc(l.Copies, func(a, b copieMail) int { return cmp.Or(cmp.Compare(a.Compte, b.Compte), cmp.Compare(a.Vers, b.Vers)) })
	slices.SortFunc(l.Alias, func(a, b aliasPersonne) int { return cmp.Compare(a.Adresse, b.Adresse) })
}

type choixPersonne struct {
	Valeur, Nom string
	N           int // machines
	Coche       bool
}

type vuePersonnes struct {
	Liste []lignePersonne
	Une   *lignePersonne // page d'une personne
	// Formulaire.
	Comptes, Cles, Mirador []choixPersonne
	Boites                 []choixPersonne
	NbLibres               int // comptes et clés à personne
	PasVus                 []string
	Muettes                []string
	Ailleurs               []clesAilleurs
}

// accesParc : tout ce que mirador sait des accès, lu une fois.
type accesParc struct {
	comptes  map[[2]string]accesPersonne // machine, compte
	cles     map[string][][2]string      // empreinte → machine, compte
	noms     map[string]string           // empreinte → nom
	mirador  map[string]compteMirador
	suivies  map[string]bool
	muettes  map[string]bool
	attente  map[string][][2]string // personne partie → accès d'une machine muette
	machines []string
	boites   map[string]boitePersonne
	// boitesLues : toutes les listes de boîtes sont lues, une absente est donc
	// supprimée.
	boitesLues bool
}

// lireBoites : les boîtes de tous les serveurs de messagerie suivis.
func (c *Console) lireBoites() (out map[string]boitePersonne, lues bool) {
	out = map[string]boitePersonne{}
	if c.opt.Messagerie == nil {
		return out, false
	}
	l := c.opt.Messagerie.Liste()
	lues = len(l) > 0
	for _, s := range l {
		e := s.Etat()
		if e.Le.IsZero() || e.Erreur != "" || len(e.Boites) == 0 || len(e.Boites) >= messagerie.MaxBoites || slices.Contains(e.Partiels, "boîtes") {
			lues = false
		}
		lien := cheminMail + "?" + url.Values{"serveur": {s.ID}, "vue": {"boites"}}.Encode()
		for _, b := range e.Boites {
			k := strings.ToLower(b.Adresse)
			if x, vu := out[k]; !vu || !x.Ouverte { // sur deux serveurs : une ouverte suffit
				out[k] = boitePersonne{Adresse: b.Adresse, Serveur: e.Nom, Lien: lien, Ouverte: b.Active && !b.SansLogin, SansLogin: b.SansLogin}
			}
		}
	}
	return out, lues
}

// ToutSes : ses comptes, ses boîtes et mirador, en une phrase.
func (l lignePersonne) ToutSes() string {
	out := slices.Concat(l.Comptes, l.Boites)
	if l.Mirador != "" {
		out = append(out, "Mirador ("+l.Mirador+")")
	}
	return strings.Join(out, ", ")
}

func (c *Console) lirePersonnes(ctx context.Context) (l []Personne) {
	_, err := lireJSONReglage(ctx, c.db, clePersonnes, &l)
	c.lectureRatee(ctx, "cybersécurité : personnes", err)
	t := c.maintenant()
	for i := range l {
		l[i].Depart = l[i].departLe(t)
	}
	return l
}

// finPrevue : la fin du dernier jour, dans le fuseau de l'interface.
func (x Personne) finPrevue() (time.Time, bool) {
	d, err := time.ParseInLocation(time.DateOnly, x.Prevu, fuseau.Load())
	return d.AddDate(0, 0, 1), err == nil
}

// departLe : départ noté, ou dernier jour passé. 0 : toujours là.
func (x Personne) departLe(t time.Time) int64 {
	if fin, ok := x.finPrevue(); x.Depart == 0 && ok && !t.Before(fin) {
		return fin.Unix()
	}
	return x.Depart
}

// DernierJour : « 05/01/2027 », vide si rien n'est prévu ou si c'est passé.
func (x Personne) DernierJour() string {
	if fin, ok := x.finPrevue(); ok && x.Depart == 0 {
		return fin.AddDate(0, 0, -1).Format("02/01/2006")
	}
	return ""
}

const rappelDepart = 7 // jours avant

// departProche : son dernier jour est dans la semaine.
func (x Personne) departProche(t time.Time) bool {
	fin, ok := x.finPrevue()
	return ok && x.departLe(t) == 0 && !t.Before(fin.AddDate(0, 0, -1-rappelDepart))
}

// departsPrevusCyber : pour préparer un départ.
func (c *Console) departsPrevusCyber(ctx context.Context, t time.Time) groupeCyber {
	g := groupeCyber{Gravite: "attention", Titre: "Départs dans les 7 jours",
		Aide: "Rien à fermer avant son dernier jour. Regarder dès maintenant ce qu'elle peut ouvrir, et à qui passer ce qu'elle seule connaît."}
	var p *accesParc
	for _, x := range c.lirePersonnes(ctx) {
		if !x.departProche(t) {
			continue
		}
		if p == nil {
			a := c.lireAcces(ctx, t)
			p = &a
		}
		g.Lignes = append(g.Lignes, ligneCyber{Objet: x.Nom, Raisons: []raisonCyber{{"dernier jour", x.DernierJour()}, {"accès ouverts", strconv.Itoa(p.de(x).Ouverts)}},
			Cle: "depart|" + x.ID + "|" + x.Prevu, Lien: vuePersonnesU + "&personne=" + url.QueryEscape(x.ID), Voir: "Voir la personne"})
	}
	return g
}

func (c *Console) lireAcces(ctx context.Context, t time.Time) accesParc {
	p := accesParc{comptes: map[[2]string]accesPersonne{}, cles: map[string][][2]string{}, noms: map[string]string{}, mirador: map[string]compteMirador{}, suivies: map[string]bool{}, attente: map[string][][2]string{}}
	anciens := c.anciensNoms()
	pour := func(quoi, expr string, f func(m, compte string, etq func(string) string)) {
		for _, e := range c.lireCyber(ctx, quoi, expr, t) {
			if m := e.Etiquettes.Get("instance"); m != "" && anciens[m] == "" {
				f(m, e.Etiquettes.Get("compte"), e.Etiquettes.Get)
			}
		}
	}
	pour("comptes", exprComptesLocaux, func(m, compte string, etq func(string) string) {
		k := [2]string{m, compte}
		x := p.comptes[k]
		x.Machine, x.Compte = m, compte
		// Débloqué ou bloqué à l'instant : deux séries ; dans le doute, ouvert.
		_, vu := p.comptes[k]
		x.Bloque = etq("etat") == "bloque" && (!vu || x.Bloque)
		p.comptes[k] = x
		p.suivies[m] = true
	})
	modifier := func(m, compte string, f func(*accesPersonne)) {
		k := [2]string{m, compte}
		if x, ok := p.comptes[k]; ok {
			f(&x)
			p.comptes[k] = x
		}
	}
	pour("comptes administrateurs", `max by (instance, compte) (last_over_time(mirador_compte_admin_connexion_timestamp_seconds[20m]))`, func(m, compte string, _ func(string) string) {
		modifier(m, compte, func(x *accesPersonne) { x.Admin = true })
	})
	pour("sudo sans mot de passe", `max by (instance, compte) (last_over_time(mirador_sudo_sans_mot_de_passe[20m]))`, func(m, compte string, _ func(string) string) {
		modifier(m, compte, func(x *accesPersonne) { x.Admin, x.SansMdp = true, true })
	})
	pour("clés SSH", exprClesPersonnes, func(m, compte string, etq func(string) string) {
		p.cles[etq("empreinte")] = append(p.cles[etq("empreinte")], [2]string{m, compte})
	})
	_, err := lireJSONReglage(ctx, c.db, cleNomsCles, &p.noms)
	c.lectureRatee(ctx, "cybersécurité : noms des clés", err)
	err = c.parcourirLignes(ctx, `SELECT nom, role, desactive FROM utilisateurs ORDER BY nom`, nil, func(lire func(...any) error) error {
		var x compteMirador
		var desactive bool
		err := lire(&x.Nom, &x.Role, &desactive)
		x.Actif = !desactive
		p.mirador[x.Nom] = x
		return err
	})
	c.lectureRatee(ctx, "cybersécurité : comptes de Mirador", err)
	p.boites, p.boitesLues = c.lireBoites()
	p.muettes, err = c.machinesMuettes(ctx, t)
	c.lectureRatee(ctx, "cybersécurité : machines", err)
	// Machine éteinte, ou assistant root arrêté : plus de relevé, donc rien ne
	// dit que l'accès est fermé. Il reste ouvert, avec la mention.
	lues := map[string]bool{}
	pour("clés SSH", `max by (instance) (last_over_time(mirador_cles_ssh_lues[20m])) == 1`, func(m, _ string, _ func(string) string) { lues[m] = true })
	ls, err := lirePointsSuivis(ctx, c, `WHERE regle_le = 0 AND machine != '' AND cle LIKE 'parti|%'`)
	c.lectureRatee(ctx, "cybersécurité : âge des points", err)
	for _, x := range ls {
		if k := strings.SplitN(x.Cle, "|", 3); len(k) == 3 && (p.muettes[x.Machine] || !lues[x.Machine]) {
			p.attente[k[1]] = append(p.attente[k[1]], [2]string{x.Machine, k[2]})
		}
	}
	ms, err := c.machines(ctx)
	c.lectureRatee(ctx, "cybersécurité : machines", err)
	for _, m := range ms {
		if m.Statut == "approuvee" && m.Type == "agent" {
			p.machines = append(p.machines, m.Nom)
		}
	}
	return p
}

// de : accès d'une personne, les ouverts d'abord.
func (p accesParc) de(x Personne) lignePersonne {
	l := lignePersonne{Personne: x}
	par := map[[2]string]*accesPersonne{}
	for k, a := range p.comptes {
		if slices.Contains(x.Comptes, a.Compte) {
			a.Compte1 = true
			par[k] = &a
		}
	}
	for _, e := range x.Cles {
		nom := cmp.Or(p.noms[e], cleSSH{Empreinte: e}.Court())
		l.NomsCles = append(l.NomsCles, nom)
		for _, k := range p.cles[e] {
			if par[k] == nil {
				a, vu := p.comptes[k]
				if !vu {
					a = accesPersonne{Machine: k[0], Compte: k[1]}
				}
				par[k] = &a
			}
			par[k].Cles = append(par[k].Cles, nom)
		}
	}
	for _, k := range p.attente[x.ID] {
		if x.Depart > 0 && par[k] == nil {
			par[k] = &accesPersonne{Machine: k[0], Compte: k[1], Compte1: slices.Contains(x.Comptes, k[1]), NonVerifie: true}
		}
	}
	for _, a := range par {
		l.Acces = append(l.Acces, *a)
		if !a.Bloque {
			l.Ouverts++
			if !a.Compte1 {
				l.Partagees++
			}
		}
	}
	slices.SortFunc(l.Acces, func(a, b accesPersonne) int {
		if a.Bloque != b.Bloque {
			return map[bool]int{false: -1, true: 1}[a.Bloque]
		}
		return cmp.Or(comparerNaturel(a.Machine, b.Machine), cmp.Compare(a.Compte, b.Compte))
	})
	for _, a := range x.Boites {
		b, vue := p.boites[strings.ToLower(a)]
		if !vue { // liste pas lue : rien ne dit qu'elle est fermée
			b = boitePersonne{Adresse: a, Lien: cheminMail, Ouverte: !p.boitesLues, NonVerifie: !p.boitesLues, Absente: p.boitesLues}
		}
		if b.Ouverte {
			l.Ouverts++
		}
		l.Courrier = append(l.Courrier, b)
	}
	if m, ok := p.mirador[x.Mirador]; ok && x.Mirador != "" {
		l.Mirador1 = &m
		if m.Actif {
			l.Ouverts++
		}
	}
	return l
}

func (c *Console) vuePersonnes(ctx context.Context, id string, t time.Time) (v vuePersonnes) {
	p := c.lireAcces(ctx, t)
	liste := c.lirePersonnes(ctx)
	prises := map[string]bool{} // comptes et clés déjà à quelqu'un
	for _, x := range liste {
		for _, k := range slices.Concat(x.Comptes, x.Cles, x.Boites) {
			prises[k] = true
		}
		l := p.de(x)
		if x.ID == id {
			v.Une = &l
		}
		v.Liste = append(v.Liste, l)
	}
	slices.SortStableFunc(v.Liste, func(a, b lignePersonne) int { // un départ pas fini d'abord
		pas := func(x lignePersonne) int { return map[bool]int{true: 0, false: 1}[x.Depart > 0 && x.Ouverts > 0] }
		return cmp.Or(cmp.Compare(pas(a), pas(b)), cmp.Compare(strings.ToLower(a.Nom), strings.ToLower(b.Nom)))
	})
	var une Personne
	if v.Une != nil {
		une = v.Une.Personne
		c.dernieresSSH(ctx, v.Une.Acces)
		c.lireCourrier(ctx, v.Une, t)
		for i, a := range v.Une.Acces {
			for _, x := range liste {
				if !a.Compte1 && slices.Contains(x.Comptes, a.Compte) {
					v.Une.Acces[i].Autre = x.Nom
				}
			}
		}
	}
	// Ce qu'on peut rattacher : comptes ouverts (sauf root) et clés.
	n := map[string]int{}
	for _, a := range p.comptes {
		if a.Compte != "root" && !a.Bloque {
			n[a.Compte]++
		}
	}
	for _, k := range une.Comptes { // plus sur aucune machine : reste coché
		n[k] += 0
	}
	for compte, nb := range n {
		coche := slices.Contains(une.Comptes, compte)
		if prises[compte] && !coche {
			continue
		}
		v.Comptes = append(v.Comptes, choixPersonne{compte, compte, nb, coche})
	}
	emps := map[string]int{}
	for e, l := range p.cles {
		vues := map[string]bool{}
		for _, k := range l {
			vues[k[0]] = true
		}
		emps[e] = len(vues)
	}
	for _, e := range une.Cles {
		emps[e] += 0
	}
	for e, nb := range emps {
		coche := slices.Contains(une.Cles, e)
		if prises[e] && !coche {
			continue
		}
		v.Cles = append(v.Cles, choixPersonne{e, cmp.Or(p.noms[e], cleSSH{Empreinte: e}.Court()), nb, coche})
	}
	ranger := func(l []choixPersonne) []choixPersonne {
		slices.SortFunc(l, func(a, b choixPersonne) int {
			if a.Coche != b.Coche {
				return map[bool]int{true: -1, false: 1}[a.Coche]
			}
			return cmp.Or(cmp.Compare(b.N, a.N), cmp.Compare(a.Nom, b.Nom))
		})
		return l[:min(len(l), maxComptesNus)]
	}
	for _, x := range append(slices.Clone(v.Comptes), v.Cles...) { // avant de couper les listes
		if !x.Coche {
			v.NbLibres++
		}
	}
	v.Comptes, v.Cles = ranger(v.Comptes), ranger(v.Cles)
	for _, b := range p.boites {
		if coche := slices.Contains(une.Boites, b.Adresse); coche || b.Ouverte && !prises[b.Adresse] {
			v.Boites = append(v.Boites, choixPersonne{Valeur: b.Adresse, Nom: b.Adresse, Coche: coche})
		}
	}
	for _, a := range une.Boites { // plus sur aucun serveur : reste cochée
		if _, vue := p.boites[strings.ToLower(a)]; !vue {
			v.Boites = append(v.Boites, choixPersonne{Valeur: a, Nom: a, Coche: true})
		}
	}
	slices.SortFunc(v.Boites, func(a, b choixPersonne) int {
		return cmp.Or(cmp.Compare(b2i(b.Coche), b2i(a.Coche)), cmp.Compare(a.Nom, b.Nom))
	})
	v.Boites = v.Boites[:min(len(v.Boites), maxBoitesVues)]
	for nom := range p.mirador {
		v.Mirador = append(v.Mirador, choixPersonne{Valeur: nom, Nom: nom, Coche: nom == une.Mirador})
	}
	slices.SortFunc(v.Mirador, func(a, b choixPersonne) int { return cmp.Compare(a.Nom, b.Nom) })
	for _, m := range p.machines {
		switch {
		case p.muettes[m]:
			v.Muettes = append(v.Muettes, m)
		case !p.suivies[m]:
			v.PasVus = append(v.PasVus, m)
		}
	}
	slices.SortFunc(v.Muettes, comparerNaturel)
	slices.SortFunc(v.PasVus, comparerNaturel)
	v.Ailleurs = c.clesAilleurs(ctx, t)
	return v
}

// dernieresSSH : dernier jour où chaque compte s'est connecté par SSH (60
// jours gardés).
func (c *Console) dernieresSSH(ctx context.Context, l []accesPersonne) {
	jours := map[[2]string]string{}
	err := c.parcourirLignes(ctx, `SELECT machine, compte, max(jour) FROM ssh_habitudes GROUP BY machine, compte`, nil, func(lire func(...any) error) error {
		var m, compte string
		var jour int
		err := lire(&m, &compte, &jour)
		jours[[2]string{m, compte}] = time.Date(jour/10000, time.Month(jour/100%100), jour%100, 0, 0, 0, 0, time.UTC).Format("02/01/2006")
		return err
	})
	c.lectureRatee(ctx, "cybersécurité : habitudes SSH", err)
	for i := range l {
		l[i].Derniere = jours[[2]string{l[i].Machine, l[i].Compte}]
	}
}

// partisCyber : ce qu'une personne partie peut encore ouvrir.
func (c *Console) partisCyber(ctx context.Context, t time.Time) groupeCyber {
	g := groupeCyber{Gravite: "erreur", Titre: "Accès encore ouverts d'une personne partie",
		Aide: "Fermer le compte (« sudo usermod -L -e 1 COMPTE ») et retirer la clé de authorized_keys. Boîte mail : la désactiver ou la supprimer sur le serveur de messagerie. Le point disparaît tout seul une fois l'accès fermé. Détail : onglet Personnes."}
	liste := slices.DeleteFunc(c.lirePersonnes(ctx), func(x Personne) bool { return x.Depart == 0 })
	if len(liste) == 0 {
		return g
	}
	p := c.lireAcces(ctx, t)
	for _, x := range liste {
		lien := vuePersonnesU + "&personne=" + url.QueryEscape(x.ID)
		l := p.de(x)
		for _, a := range l.Acces {
			if a.Bloque {
				continue
			}
			y := ligneCyber{Machine: a.Machine, Objet: x.Nom, Cle: coupeCle("parti|" + a.Machine + "|" + x.ID + "|" + a.Compte), Lien: lien, Voir: "Voir la personne"}
			if a.Compte1 {
				y.Raisons = append(y.Raisons, raisonCyber{"compte", a.Compte})
			}
			for _, k := range a.Cles {
				y.Raisons = append(y.Raisons, raisonCyber{"clé SSH", k})
			}
			if a.NonVerifie {
				y.Raisons = append(y.Raisons, raisonCyber{Texte: "pas revérifié : plus de relevé"})
			}
			g.Lignes = append(g.Lignes, y)
		}
		for _, b := range l.Courrier {
			if !b.Ouverte {
				continue
			}
			y := ligneCyber{Objet: x.Nom, Raisons: []raisonCyber{{"boîte mail", b.Adresse}}, Cle: coupeCle("parti-boite|" + x.ID + "|" + b.Adresse), Lien: lien, Voir: "Voir la personne"}
			if b.NonVerifie {
				y.Raisons = append(y.Raisons, raisonCyber{Texte: "pas revérifié : plus de relevé"})
			}
			g.Lignes = append(g.Lignes, y)
		}
		if l.Mirador1 != nil && l.Mirador1.Actif {
			g.Lignes = append(g.Lignes, ligneCyber{Objet: x.Nom, Raisons: []raisonCyber{{"compte de Mirador", x.Mirador}}, Cle: coupeCle("parti-mirador|" + x.ID), Lien: lien, Voir: "Voir la personne"})
		}
	}
	return g
}

// postPersonne : ajouter, modifier, départ, retour, retirer.
func (c *Console) postPersonne(q *req, action string) {
	ctx, f := q.r.Context(), champs{q}
	id := f.texte("personne")
	vers := vuePersonnesU
	c.verrouCyber.Lock()
	defer c.verrouCyber.Unlock()
	var l []Personne
	if _, err := lireJSONReglage(ctx, c.db, clePersonnes, &l); err != nil {
		c.retour(q, vers, err, "")
		return
	}
	i := slices.IndexFunc(l, func(x Personne) bool { return x.ID == id })
	if i < 0 && (action != "enregistrer" || id != "") {
		c.retour(q, vers, errors.New("personne inconnue"), "")
		return
	}
	if i >= 0 {
		vers += "&personne=" + url.QueryEscape(id)
	}
	fait, oublier := "", false // oublier : ses points ne sont pas « réglés »
	switch action {
	case "enregistrer":
		x := Personne{Nom: f.texte("nom"), Comptes: valeursUniques(q.r.PostForm["compte"]), Cles: valeursUniques(q.r.PostForm["cle"]), Mirador: f.texte("mirador"), Boites: valeursUniques(q.r.PostForm["boite"])}
		if err := x.valider(); err != nil {
			c.retour(q, vers, err, "")
			return
		}
		fait = "personne enregistrée"
		if i >= 0 {
			x.ID, x.Depart, x.Prevu = l[i].ID, l[i].Depart, l[i].Prevu
			l[i] = x
			break
		}
		if len(l) >= maxPersonnes {
			c.retour(q, vers, errors.New("trop de personnes : en retirer quelques-unes"), "")
			return
		}
		var b [6]byte
		_, _ = rand.Read(b[:])
		x.ID = hex.EncodeToString(b[:])
		l = append(l, x)
		vers += "&personne=" + x.ID
		i = len(l) - 1
	case "depart":
		jour := f.texte("dernier")
		if jour == "" {
			l[i].Depart, l[i].Prevu, fait = q.t.Unix(), "", "départ noté : voici ce qui reste à fermer"
			break
		}
		l[i].Depart, l[i].Prevu = 0, jour
		if fin, ok := l[i].finPrevue(); !ok || fin.Before(q.t.AddDate(-2, 0, 0)) || fin.After(q.t.AddDate(2, 0, 0)) {
			c.retour(q, vers, errors.New("dernier jour : une date, à deux ans près"), "")
			return
		}
		if fait = "départ noté : voici ce qui reste à fermer"; l[i].departLe(q.t) == 0 {
			fait = "départ prévu : un message sept jours avant, puis le lendemain"
		}
	case "retour":
		l[i].Depart, l[i].Prevu, fait, oublier = 0, "", "départ annulé", true
	case "retirer":
		fait, oublier = "personne retirée de la liste ; ses accès n'ont pas changé", true
		vers = vuePersonnesU
	default:
		c.retour(q, vers, errors.New("action inconnue"), "")
		return
	}
	nom := l[i].Nom
	if action == "retirer" {
		l = slices.Delete(l, i, i+1)
	}
	brut, err := json.Marshal(l)
	if err == nil {
		err = c.ecrireReglageAudite(ctx, clePersonnes, string(brut), "cyber_personne_"+action, nom, q)
	}
	if err == nil && oublier {
		_, err = c.db.ExecContext(ctx, `DELETE FROM cyber_points WHERE cle LIKE 'parti|' || ?1 || '|%' OR cle = 'parti-mirador|' || ?1 OR cle LIKE 'parti-boite|' || ?1 || '|%'`, id)
	}
	c.oublierCompteurCyber()
	c.retour(q, vers, err, fait)
}

func valeursUniques(l []string) (out []string) {
	for _, x := range l {
		if x = strings.TrimSpace(x); x != "" && !slices.Contains(out, x) {
			out = append(out, x)
		}
	}
	return out
}

func (x Personne) valider() error {
	switch {
	case x.Nom == "" || len([]rune(x.Nom)) > 60 || strings.ContainsAny(x.Nom, "\r\n"):
		return errors.New("nom : 1 à 60 caractères")
	case len(x.Comptes) > maxLiens || len(x.Cles) > maxLiens || len(x.Boites) > maxLiens:
		return errors.New("trente comptes, trente clés et trente boîtes mail au plus par personne")
	case slices.ContainsFunc(x.Boites, func(a string) bool { return len(a) > 254 || strings.ContainsAny(a, "|\r\n") }):
		return errors.New("boîte mail inattendue")
	case slices.ContainsFunc(x.Comptes, func(k string) bool { return len(k) > 100 || k == "root" || strings.ContainsAny(k, "|\r\n") }):
		return errors.New("compte inattendu")
	case slices.ContainsFunc(x.Cles, func(k string) bool { return !reEmpreinteSSH.MatchString(k) }):
		return errors.New("clé inattendue")
	case len(x.Mirador) > 100:
		return errors.New("compte de Mirador inattendu")
	}
	return nil
}
