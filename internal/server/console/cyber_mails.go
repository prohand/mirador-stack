// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"

	"golang.org/x/net/publicsuffix"

	"mirador-stack/internal/server/auth"
	"mirador-stack/internal/server/dnspublic"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/messagerie"
)

// Suite de la page « Cybersécurité » : comptes administrateurs oubliés (SPEC
// § 371), adresses sur une liste noire (§ 372), domaines protégés contre les
// faux mails (§ 373), sites sans HSTS (§ 374).

const (
	oubliApres = 90 * 24 * time.Hour
	// ssh_habitudes garde 60 jours : « pas vu » ne se dit qu'avec un recul
	// presque complet.
	reculHabitudes = 50
	compteAncien   = "30d"
)

// comptesOubliesCyber : comptes administrateurs dont personne ne se sert.
func (c *Console) comptesOubliesCyber(ctx context.Context, t time.Time) groupeCyber {
	g := groupeCyber{Gravite: "info", Titre: "Comptes administrateurs pas utilisés depuis trois mois",
		Aide: "Un compte oublié est une porte de plus. S'il ne sert plus : « sudo usermod -L -e 1 COMPTE » le bloque (« -U -e \"\" » pour revenir en arrière). Compte d'un programme ou de secours : « C'est voulu »."}
	vus, recul := c.habitudesSSH(ctx, t)
	// Compte déjà là il y a un mois : un compte créé hier n'est pas oublié.
	ancien := map[string]bool{}
	for _, e := range c.lireCyber(ctx, "comptes oubliés", `count by (instance, compte) (last_over_time(mirador_compte_admin_connexion_timestamp_seconds[2d] offset `+compteAncien+`))`, t) {
		ancien[e.Etiquettes.Get("instance")+"\x00"+e.Etiquettes.Get("compte")] = true
	}
	for _, e := range c.lireCyber(ctx, "comptes oubliés", `max by (instance, compte) (last_over_time(mirador_compte_admin_connexion_timestamp_seconds[1h]))`, t) {
		m, compte := e.Etiquettes.Get("instance"), e.Etiquettes.Get("compte")
		if m == "" || compte == "" || vus[m+"\x00"+compte] {
			continue
		}
		l := ligneCyber{Machine: m, Objet: compte, Lien: lienMachine(m), Voir: "Voir la machine", Cle: coupeCle("oubli|" + m + "|" + compte), ClePartout: coupeCle("oubli*|" + compte)}
		switch v := e.Valeur; {
		case v > 0:
			le := time.Unix(int64(v), 0)
			if t.Sub(le) < oubliApres {
				continue
			}
			l.Raisons = []raisonCyber{{"dernière connexion", le.In(fuseau.Load()).Format("02/01/2006")}}
		case !ancien[m+"\x00"+compte]:
			continue
		case v == 0: // une session graphique n'y est pas toujours notée
			l.Raisons = []raisonCyber{{Texte: "jamais connecté par SSH ni au terminal"}}
		case recul[m] >= reculHabitudes: // système sans lastlog
			l.Raisons = []raisonCyber{{Texte: "aucune connexion SSH vue depuis deux mois"}}
		default:
			continue
		}
		g.Lignes = append(g.Lignes, l)
	}
	return g
}

// miradorOubliesCyber : comptes de l'interface que personne n'ouvre (SPEC
// § 488). Toutes les façons de se connecter comptent, et les appareils restés
// connectés.
func (c *Console) miradorOubliesCyber(ctx context.Context, t time.Time) groupeCyber {
	g := groupeCyber{Gravite: "info", Titre: "Comptes de Mirador pas utilisés depuis trois mois",
		Aide: "Un compte oublié est une porte de plus. S'il ne sert plus : le désactiver dans la page Utilisateurs. Compte de secours : « C'est voulu »."}
	ouvertes := map[string]bool{}
	for _, s := range c.sessions.Lister() {
		ouvertes[s.Nom] = true
	}
	avant := t.Add(-oubliApres).Unix()
	err := c.parcourirLignes(ctx, `SELECT nom, role, max(connecte_le,
			coalesce((SELECT max(vu_le) FROM appareils_confiance WHERE utilisateur_id = u.id), 0),
			coalesce((SELECT max(utilise_le) FROM passkeys WHERE utilisateur_id = u.id), 0),
			coalesce((SELECT max(vue_le) FROM adresses_connues WHERE utilisateur_id = u.id), 0)) AS vu
		FROM utilisateurs u WHERE desactive = 0 AND (totp != '' OR oidc_sujet != '') AND cree_le < ?1 AND vu < ?1 ORDER BY nom`, []any{avant}, func(lire func(...any) error) error {
		var nom, role string
		var vu int64
		if err := lire(&nom, &role, &vu); err != nil || ouvertes[nom] {
			return err
		}
		r := []raisonCyber{{Texte: "jamais connecté"}}
		if vu > 0 {
			r = []raisonCyber{{"dernière connexion", time.Unix(vu, 0).In(fuseau.Load()).Format("02/01/2006")}}
		}
		if role == auth.RoleAdmin {
			r = append(r, raisonCyber{Texte: "administrateur"})
		}
		g.Lignes = append(g.Lignes, ligneCyber{Objet: nom, Raisons: r, Cle: coupeCle("mirador-oubli|" + nom), Lien: "/users", Voir: "Page Utilisateurs"})
		return nil
	})
	c.lectureRatee(ctx, "cybersécurité : comptes de Mirador", err)
	return g
}

const attente2FA = 7 * 24 * time.Hour

// miradorSans2FACyber : comptes de l'interface dont la 2FA n'a pas été créée
// (SPEC § 489). Le premier qui a le mot de passe la crée à sa place. La
// semaine repart quand un administrateur efface la 2FA, change le mot de
// passe ou réactive le compte.
func (c *Console) miradorSans2FACyber(ctx context.Context, t time.Time) groupeCyber {
	g := groupeCyber{Gravite: "attention", Titre: "Comptes de Mirador sans 2FA depuis une semaine",
		Aide: "Le premier qui a son mot de passe crée la 2FA à sa place et entre. Demander à la personne de se connecter une fois ; sinon désactiver ou supprimer le compte."}
	err := c.parcourirLignes(ctx, `SELECT nom, role, cree_le FROM utilisateurs u WHERE desactive = 0 AND totp = '' AND oidc_sujet = '' AND cree_le < ?1
		AND NOT EXISTS (SELECT 1 FROM audit WHERE le >= ?1 AND objet = u.nom AND action IN ('utilisateur_2fa_reinitialiser', 'utilisateur_mot_de_passe', 'utilisateur_activer'))
		ORDER BY nom`, []any{t.Add(-attente2FA).Unix()}, func(lire func(...any) error) error {
		var nom, role string
		var cree int64
		if err := lire(&nom, &role, &cree); err != nil {
			return err
		}
		r := []raisonCyber{{"compte créé le", time.Unix(cree, 0).In(fuseau.Load()).Format("02/01/2006")}}
		if role == auth.RoleAdmin {
			r = append(r, raisonCyber{Texte: "administrateur"})
		}
		g.Lignes = append(g.Lignes, ligneCyber{Objet: nom, Raisons: r, Cle: coupeCle("mirador-2fa|" + nom), Lien: "/users", Voir: "Page Utilisateurs"})
		return nil
	})
	c.lectureRatee(ctx, "cybersécurité : comptes sans 2FA", err)
	return g
}

const transfertFini = 30 // jours sans copie : la règle de tri est retirée, ou la boîte est vide

// transfertsCyber : règles de tri qui envoient une copie dehors (mailcow). Le
// point reste, alors que l'alerte part après un jour (SPEC § 489).
func (c *Console) transfertsCyber(ctx context.Context, t time.Time) []groupeCyber {
	nouveaux := groupeCyber{Gravite: "attention", Titre: "Nouveaux transferts de mails vers l'extérieur",
		Aide: "Une règle de tri envoie une copie à une adresse jamais vue : c'est ce que fait un pirate après un vol de mot de passe. Demander à la personne ; sinon changer son mot de passe et retirer la règle. Normal : « C'est voulu ». Le point part 30 jours après la dernière copie."}
	anciens := groupeCyber{Gravite: "info", Titre: "Transferts de mails vers l'extérieur",
		Aide: "Ces copies partaient déjà quand Mirador a commencé à regarder. À vérifier une fois avec la personne, puis « C'est voulu ». Le point part 30 jours après la dernière copie."}
	if c.opt.Messagerie == nil {
		return nil
	}
	for _, s := range c.opt.Messagerie.Liste() {
		l, err := s.Transferts(ctx, t.AddDate(0, 0, -transfertFini), false)
		c.lectureRatee(ctx, "cybersécurité : transferts de mails", err)
		for _, x := range l {
			p := ligneCyber{Objet: x.Compte, Texte: x.Vers, Cle: coupeCle("mail-transfert|" + x.Compte + "|" + x.Vers), Depuis: time.Unix(x.Premier, 0),
				Lien: cheminMail + "?" + url.Values{"serveur": {s.ID}, "vue": {"protection"}}.Encode() + "#transferts", Voir: "Voir les transferts"}
			if x.Nouveau {
				nouveaux.Lignes = append(nouveaux.Lignes, p)
			} else {
				anciens.Lignes = append(anciens.Lignes, p)
			}
		}
	}
	return []groupeCyber{nouveaux, anciens}
}

// maxAliasDehors : lignes montrées ; au-delà, la page Messagerie dit tout.
const maxAliasDehors = 200

// domainesInternes : ceux de tous les serveurs de messagerie suivis.
func (c *Console) domainesInternes() map[string]bool {
	out := map[string]bool{}
	for _, s := range c.opt.Messagerie.Liste() {
		maps.Copy(out, s.Etat().Internes())
	}
	return out
}

// aliasDehorsCyber : alias qui livrent à une adresse d'ailleurs (mailcow ;
// SPEC § 490). Un point par destination : une nouvelle est un nouveau point.
func (c *Console) aliasDehorsCyber() groupeCyber {
	g := groupeCyber{Gravite: "info", Titre: "Alias qui envoient les mails dehors",
		Aide: "Les mails reçus par cet alias partent chez un autre hébergeur. Vérifier que l'adresse est toujours la bonne (ancien employé, prestataire parti) ; sinon la retirer dans mailcow. Normal : « C'est voulu »."}
	if c.opt.Messagerie == nil {
		return g
	}
	nous := c.domainesInternes()
	for _, s := range c.opt.Messagerie.Liste() {
		e := s.Etat()
		if len(e.Domaines) == 0 { // vos domaines pas encore lus : tout semblerait dehors
			continue
		}
		for _, a := range e.Alias {
			for _, v := range a.Vers {
				if a.Actif && messagerie.Dehors(v, nous) && len(g.Lignes) < maxAliasDehors {
					g.Lignes = append(g.Lignes, ligneCyber{Objet: a.Adresse, Texte: v, Cle: coupeCle("mail-alias|" + a.Adresse + "|" + v),
						Lien: cheminMail + "?" + url.Values{"serveur": {s.ID}, "vue": {"boites"}}.Encode() + "#alias", Voir: "Voir les alias"})
				}
			}
		}
	}
	return g
}

// versionMailCyber : mailcow en retard (Stalwart ne dit pas sa version). Une
// version sort presque chaque mois : à faire dès deux mois de retard.
func (c *Console) versionMailCyber() groupeCyber {
	g := groupeCyber{Gravite: "info", Titre: "Serveur de messagerie pas à jour",
		Aide: "Les versions de mailcow corrigent souvent des failles. Lire les notes de version, faire une sauvegarde, puis dans le dossier de mailcow : « ./update.sh »."}
	if c.opt.Messagerie == nil {
		return g
	}
	for _, s := range c.opt.Messagerie.Liste() {
		e := s.Etat()
		if !e.Retard() {
			continue
		}
		if e.MoisRetard() >= 2 {
			g.Gravite = "attention"
		}
		// « C'est voulu » vaut pour cette version, pas pour la suivante.
		g.Lignes = append(g.Lignes, ligneCyber{Objet: e.Nom, Texte: e.Version + " → " + e.Derniere, Cle: coupeCle("mail-version|" + s.ID + "|" + e.Derniere),
			Lien: cheminMail + "?" + url.Values{"serveur": {s.ID}}.Encode(), Voir: "Voir le serveur"})
	}
	return g
}

const maxBoitesOubliees = 100

// boitesOublieesCyber : boîtes ouvertes où personne ne se connecte. mailcow
// seulement : Stalwart ne dit pas la dernière connexion. Jamais ouverte : dit
// seulement si mailcow donne sa date de création, elle est peut-être neuve.
func (c *Console) boitesOublieesCyber(t time.Time) groupeCyber {
	g := groupeCyber{Gravite: "info", Titre: "Boîtes mail pas ouvertes depuis trois mois",
		Aide: "Une boîte oubliée est une porte de plus, et ses mails ne sont lus par personne. Si elle ne sert plus : la désactiver dans mailcow. Boîte partagée ou de secours : « C'est voulu »."}
	if c.opt.Messagerie == nil {
		return g
	}
	avant := t.Add(-oubliApres).Unix()
	for _, s := range c.opt.Messagerie.Liste() {
		for _, b := range s.Etat().Boites {
			if !b.Active || b.SansLogin || len(g.Lignes) >= maxBoitesOubliees {
				continue
			}
			l := ligneCyber{Objet: b.Adresse, Cle: coupeCle("mail-oubli|" + b.Adresse), Voir: "Voir la boîte",
				Lien: cheminMail + "?" + url.Values{"serveur": {s.ID}, "vue": {"boites"}}.Encode()}
			switch {
			case b.DerniereCnx > 0 && b.DerniereCnx < avant:
				l.Raisons = []raisonCyber{{"dernière connexion", time.Unix(b.DerniereCnx, 0).In(fuseau.Load()).Format("02/01/2006")}}
			case b.DerniereCnx == 0 && b.CreeLe > 0 && b.CreeLe < avant:
				l.Raisons = []raisonCyber{{Texte: "jamais ouverte"}}
			default:
				continue
			}
			g.Lignes = append(g.Lignes, l)
		}
	}
	return g
}

// habitudesSSH : comptes vus par SSH ces 60 derniers jours, et depuis combien
// de jours chaque machine est suivie.
func (c *Console) habitudesSSH(ctx context.Context, t time.Time) (vus map[string]bool, recul map[string]int) {
	vus, recul = map[string]bool{}, map[string]int{}
	rows, err := c.db.QueryContext(ctx, `SELECT machine, compte, min(jour) FROM ssh_habitudes GROUP BY machine, compte`)
	if err != nil {
		c.lectureRatee(ctx, "cybersécurité : habitudes SSH", err)
		return vus, recul
	}
	defer rows.Close()
	for rows.Next() {
		var m, compte string
		var jour int
		if err := rows.Scan(&m, &compte, &jour); err != nil {
			c.lectureRatee(ctx, "cybersécurité : habitudes SSH", err)
			break
		}
		vus[m+"\x00"+compte] = true
		d := time.Date(jour/10000, time.Month(jour/100%100), jour%100, 0, 0, 0, 0, time.UTC)
		recul[m] = max(recul[m], int(t.Sub(d)/(24*time.Hour)))
	}
	c.lectureRatee(ctx, "cybersécurité : habitudes SSH", rows.Err())
	return vus, recul
}

func (c *Console) lireDNSPublic(ctx context.Context) dnspublic.Resultats {
	r, err := dnspublic.Lire(ctx, c.db)
	c.lectureRatee(ctx, "DNS public", err)
	return r
}

// listesNoiresCyber : vos adresses sur une liste noire du mail, ou dans les
// listes d'adresses malveillantes déjà téléchargées (SPEC § 356).
func (c *Console) listesNoiresCyber(ctx context.Context) groupeCyber {
	g := groupeCyber{Gravite: "attention", Titre: "Vos adresses sur une liste noire",
		Aide: "Souvent le signe d'une machine piratée ou d'une boîte mail volée qui envoie du spam. Trouver la cause d'abord, puis demander le retrait sur le site de la liste : onglet Vu d'Internet."}
	r := c.lireDNSPublic(ctx)
	noms := c.machinesParAdresse(ctx)
	toutes := map[string]bool{}
	for a := range r.Adresses {
		toutes[a] = true
	}
	for a := range noms {
		toutes[a] = true
	}
	for a := range toutes {
		l := ligneCyber{Objet: a, Lien: cheminInternet, Voir: "Voir les listes"}
		if n := noms[a]; len(n) > 0 {
			l.Machine = n[0]
		}
		var listes []string
		for _, p := range r.Adresses[a].Listes {
			listes = append(listes, p.Nom)
		}
		if ip, err := netip.ParseAddr(a); err == nil && !flotte.AdresseLocale(ip) {
			if connues, _ := c.opt.Malveillants.Chercher(ip); len(connues) > 0 {
				listes = append(listes, connues...)
				if len(r.Adresses[a].Listes) == 0 {
					l.Lien, l.Voir = "/address?ip="+url.QueryEscape(a), "Voir l'adresse"
				}
			}
		}
		if len(listes) == 0 {
			continue
		}
		l.Texte = strings.Join(listes, ", ")
		l.Cle = coupeCle("listee|" + a + "|" + l.Texte) // une liste de plus : à revoir
		g.Lignes = append(g.Lignes, l)
	}
	return g
}

// domainesMailCyber : domaines qu'un tiers peut imiter par mail.
func (c *Console) domainesMailCyber(ctx context.Context, accepte map[string]bool) []groupeCyber {
	graves := groupeCyber{Gravite: "erreur", Titre: "Mails : protection d'un domaine cassée",
		Aide: "« +all » laisse n'importe qui écrire en votre nom ; une clé DKIM différente fait refuser vos propres mails. Détail et correction : page Domaines."}
	faibles := groupeCyber{Gravite: "attention", Titre: "Domaines faciles à imiter par mail",
		Aide: "SPF, DKIM et DMARC disent aux autres serveurs quels mails viennent vraiment de vous. Ce sont des lignes TXT à ajouter dans le DNS. Détail : page Domaines."}
	for d, x := range c.lireDNSPublic(ctx).Domaines {
		// Un point accepté seul (page Domaines) ne compte plus (SPEC § 472).
		gravite, l := x.Faibles(func(p dnspublic.PointNomme) bool { return couvert(accepte, cleMail(p.Etat, d, p.Nom)) })
		if gravite == "" { // tous acceptés : compté avec les acceptés
			var tous []string
			if gravite, tous = x.Faibles(nil); gravite == "" {
				continue
			}
			l = tous[:1]
			for _, p := range x.Points() {
				if p.Nom == tous[0] {
					gravite = p.Etat
				}
			}
		}
		p := ligneCyber{Objet: d, Texte: strings.Join(l, ", "), Lien: lienDomaine(d) + "#mails", Voir: "Voir le domaine", Cle: cleMail(gravite, d, strings.Join(l, ","))}
		if gravite == dnspublic.Erreur {
			graves.Lignes = append(graves.Lignes, p)
		} else {
			faibles.Lignes = append(faibles.Lignes, p)
		}
	}
	return []groupeCyber{graves, faibles}
}

// volsCyber : boîtes ouvertes après des essais ratés, de la semaine (SPEC § 378).
func (c *Console) volsCyber(ctx context.Context, t time.Time) groupeCyber {
	g := groupeCyber{Gravite: "erreur", Titre: "Mots de passe de boîtes mail peut-être volés",
		Aide: "Plusieurs mots de passe refusés, puis une ouverture réussie, depuis une adresse jamais vue pour cette boîte. Demander à la personne ; sinon changer son mot de passe et vérifier ses règles de transfert."}
	for _, x := range c.volsMail(ctx, t.Add(-recent)) {
		g.Lignes = append(g.Lignes, ligneCyber{Objet: x.Compte, Texte: x.IP, Cle: coupeCle("mailvol|" + x.Compte + "|" + x.IP),
			Lien: cheminMail + "?" + url.Values{"serveur": {x.Serveur}, "vue": {"protection"}}.Encode() + "#suspects", Voir: "Voir les connexions"})
	}
	return g
}

// hstsCyber : sites des sondes HTTPS qui n'imposent pas le HTTPS.
func (c *Console) hstsCyber(ctx context.Context, t time.Time) groupeCyber {
	g := groupeCyber{Gravite: "info", Titre: "Sites qui n'imposent pas le HTTPS (HSTS)",
		Aide: "Sans cet en-tête, un navigateur peut encore être dévié vers une copie en HTTP. À ajouter sur le serveur web, une fois sûr que tout le site marche en HTTPS : « Strict-Transport-Security: max-age=31536000 »."}
	es, err := c.instantParc(ctx, `max by (sonde, cible) (last_over_time(mirador_sonde_hsts[`+fenetreSondes+`])) == 0`, t)
	c.lectureRatee(ctx, "cybersécurité : HSTS", err)
	for _, e := range es {
		nom := e.Etiquettes.Get("sonde")
		l := ligneCyber{Cle: coupeCle("hsts|" + nom), Objet: nom, Lien: "/probes/" + url.PathEscape(nom), Voir: "Voir la sonde"}
		if u, err := url.Parse(e.Etiquettes.Get("cible")); err == nil {
			if _, err := netip.ParseAddr(u.Hostname()); err == nil { // HSTS ne vaut pas pour une adresse IP (RFC 6797)
				continue
			}
			l.Texte = u.Host
		}
		g.Lignes = append(g.Lignes, l)
	}
	return g
}

// --- Page Domaines et onglet « Vu d'Internet » --------------------------------

type vueMails struct {
	Possible  bool
	Texte     string // domaines écrits
	Domaines  []domaineMail
	Proposes  []string // domaines des sondes, pas encore vérifiés
	Le        int64
	Muettes   []string
	NbListes  int
	DuServeur bool // au moins un domaine vient d'un serveur de messagerie
	cles      map[string]dnspublic.Cle
}

func (c *Console) vueMails(ctx context.Context) vueMails {
	v := vueMails{Possible: c.opt.DNSPublic != nil, NbListes: len(dnspublic.ListesNoires)}
	if !v.Possible {
		return v
	}
	ecrits, err := dnspublic.LireDomaines(ctx, c.db)
	c.lectureRatee(ctx, "domaines", err)
	v.Texte = strings.Join(ecrits, "\n")
	r := c.lireDNSPublic(ctx)
	v.Le, v.Muettes = r.Le, r.Muettes
	tous, cles, err := c.opt.DNSPublic.Domaines(ctx)
	v.cles = cles
	c.lectureRatee(ctx, "domaines", err)
	for _, d := range tous {
		x, connu := r.Domaines[d]
		v.Domaines = append(v.Domaines, domaineMail{d, x, connu})
		v.DuServeur = v.DuServeur || !slices.Contains(ecrits, d)
	}
	sondes, err := flotte.LireSondes(ctx, c.db)
	c.lectureRatee(ctx, "domaines des sondes", err)
	for _, s := range sondes {
		u, err := url.Parse(s.Cible)
		if err != nil || u.Host == "" {
			continue
		}
		if d, err := publicsuffix.EffectiveTLDPlusOne(strings.ToLower(u.Hostname())); err == nil && !slices.Contains(tous, d) && !slices.Contains(v.Proposes, d) {
			if ok, err := dnspublic.Valider([]string{d}); err == nil && len(ok) == 1 {
				v.Proposes = append(v.Proposes, d)
			}
		}
	}
	slices.Sort(v.Proposes)
	v.Proposes = v.Proposes[:min(len(v.Proposes), 30)]
	return v
}

// postDomaines : domaines à vérifier.
func (c *Console) postDomaines(q *req) {
	const vers = cheminDomaines + "#domaines-suivis"
	if c.opt.DNSPublic == nil {
		c.retour(q, cheminDomaines, errors.New("action inconnue"), "")
		return
	}
	if f := (champs{q}); f.texte("action") == "relire" {
		c.relireDomaines(q)
		return
	}
	mots := strings.FieldsFunc(champs{q}.texte("domaines"), func(r rune) bool { return strings.ContainsRune(" ,;\t\r\n", r) })
	l, err := dnspublic.Valider(append(mots, q.r.PostForm["propose"]...))
	if err == nil {
		err = c.enregistrerDomaines(q, l)
	}
	if err != nil {
		garderCoches(q, "domaines", "propose")
	}
	ok := "domaines enregistrés : première vérification dans une minute environ"
	if len(l) == 0 {
		ok = "plus aucun domaine écrit ici"
	}
	c.retour(q, vers, err, ok)
}

// enregistrerDomaines : liste déjà validée, puis relecture dans la foulée.
func (c *Console) enregistrerDomaines(q *req, l []string) error {
	brut, err := json.Marshal(l)
	if err != nil {
		return err
	}
	if err := c.ecrireReglageAudite(q.r.Context(), dnspublic.CleReglage(), string(brut), "domaines_mail", strings.Join(l, ", "), q); err != nil {
		return err
	}
	if c.opt.DNSPublic != nil {
		c.opt.DNSPublic.Demander()
	}
	if c.opt.Domaines != nil {
		c.opt.Domaines.Demander(false)
	}
	if c.opt.Certificats != nil {
		c.opt.Certificats.Demander()
	}
	c.oublierCompteurCyber()
	return nil
}
