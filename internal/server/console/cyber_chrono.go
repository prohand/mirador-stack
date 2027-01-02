// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"cmp"
	"context"
	"encoding/json"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/changements"
	"mirador-stack/internal/server/cyber"
)

// Onglet « Chronologie » (SPEC § 352) : tout ce que mirador a vu d'une
// machine ou d'une adresse, sur une seule ligne de temps.

const maxChrono = 300 // lignes montrées

type ligneChrono struct {
	Le              time.Time
	Depuis          time.Time // premier de la tranche (vide : un seul)
	Titre, Classe   string
	Texte           string // déjà traduit
	Machine, IP     string
	Lien            string
	Malveillante    bool
	N               int
	MachineInconnue bool               // pare-feu ou équipement : pas de page
	Type            *cyber.TypeAttaque // à quoi ça ressemble (SPEC § 514)
}

// etapeChrono : filtre par moment d'une attaque.
type etapeChrono struct {
	cyber.EtapeAttaque
	N     int
	Actif bool
	Lien  string
}

func typeAttaque(t cyber.TypeAttaque, ok bool) *cyber.TypeAttaque {
	if !ok {
		return nil
	}
	return &t
}

type jourChrono struct {
	Titre  string
	Lignes []ligneChrono
}

type donneesChrono struct {
	Machine, IP, Periode string
	Quoi                 string // vide : tout ; voir quoiChrono
	Quois                []ongletCyber
	Tout                 bool // avec les essais ratés et les attaques web
	Erreur               string
	Machines             []string
	Jours                []jourChrono
	Total                int
	Coupe                bool
	Etape                string // filtre
	Etapes               []etapeChrono
}

// genresChrono : titre et couleur (comme la page Événements).
var genresChrono = map[string][2]string{
	cyber.SSHOK: {"Connexion SSH", "c-ok"}, cyber.SSHRate: {"SSH ratée", "c-so"}, cyber.Sudo: {"sudo", "c-lg"},
	cyber.SudoRefuse: {"sudo refusé", "c-av"}, cyber.Entree: {"Connexion suspecte", "c-al"},
	cyber.WebAttaque: {"Attaque web", "c-so"}, cyber.WebServi: {"Fichier exposé", "c-al"}, cyber.Sortie: {"Sortie suspecte", "c-al"},
	cyber.WinOK: {"Bureau à distance", "c-ok"}, cyber.WinRate: {"Connexion ratée", "c-so"},
	cyber.WinVerrou: {"Compte verrouillé", "c-av"}, cyber.JournalVide: {"Journal effacé", "c-al"},
}

// texteChrono : la phrase d'un événement.
func texteChrono(l i18n.Langue, x cyber.Evenement) string {
	compte := x.Compte
	if compte == "" {
		compte = i18n.T(l, "compte inconnu")
	}
	switch x.Type {
	case cyber.SSHOK, cyber.WinOK:
		if x.Detail != "" {
			return compte + " · " + x.Detail
		}
		return compte
	case cyber.SSHRate:
		return i18n.Valeur(l, nombreLisible(x.N)) + " " + accorderL(l, x.N, "essai(s) raté(s)")
	case cyber.WinRate:
		return compte + " · " + i18n.Valeur(l, nombreLisible(x.N)) + " " + accorderL(l, x.N, "essai(s) raté(s)")
	case cyber.Sudo:
		return i18n.Tf(l, "%s a lancé %s en root", compte, x.Detail)
	case cyber.Entree:
		var r []string
		for _, s := range strings.Split(x.Detail, ", ") {
			r = append(r, i18n.T(l, s))
		}
		return compte + " · " + strings.Join(r, ", ")
	case cyber.WebAttaque:
		genre, reste, _ := strings.Cut(x.Detail, " · ")
		switch {
		case genre == "" && reste == "":
			return i18n.T(l, "autres attaques")
		case reste == "": // l'agent n'a pas gardé d'exemple
			return i18n.T(l, titresAttaque[genre])
		}
		return i18n.T(l, titresAttaque[genre]) + " · " + reste
	case cyber.WebServi, cyber.Sortie:
		return x.Detail
	case cyber.SudoRefuse, cyber.WinVerrou, cyber.JournalVide:
		return compte
	}
	return x.Detail
}

// titresAttaque : genres reconnus par l'agent (protocole.GenresAttaque).
var titresAttaque = map[string]string{"sql": "injection SQL", "xss": "script injecté (XSS)", "commande": "exécution de commande",
	"remontée": "lecture de fichiers du système", "fichier": "fichier sensible", "connexion": "page de connexion", "": "autres"}

// quoiChrono : filtre par genre (SPEC § 401).
var quoiChrono = []ongletCyber{{"", "Tout"}, {"connexions", "Connexions et sudo"}, {"changements", "Changements"}, {"alertes", "Alertes"}}

// chronoCyber : lit et mélange les sources.
func (c *Console) chronoCyber(q *req) donneesChrono {
	ctx, v := q.r.Context(), q.r.URL.Query()
	d := donneesChrono{Machine: strings.TrimSpace(v.Get("machine")), IP: strings.TrimSpace(v.Get("ip")), Periode: v.Get("periode"), Tout: v.Get("tout") == "1", Quoi: v.Get("quoi"), Quois: quoiChrono}
	if v.Get("vue") == "changements" { // ancien onglet
		d.Quoi, d.Periode = "changements", cmp.Or(d.Periode, "7j")
	}
	if !slices.ContainsFunc(quoiChrono, func(x ongletCyber) bool { return x.Cle == d.Quoi }) {
		d.Quoi = ""
	}
	veut := func(quoi string) bool { return d.Quoi == "" || d.Quoi == quoi }
	duree := 24 * time.Hour
	switch d.Periode {
	case "7j":
		duree = 7 * unJour
	case "30j":
		duree = 30 * unJour
	default:
		d.Periode = "24h"
	}
	if ms, err := c.machines(ctx); err == nil {
		for _, m := range ms {
			if m.Statut == "approuvee" {
				d.Machines = append(d.Machines, m.Nom)
			}
		}
	}
	if d.IP != "" {
		a, err := netip.ParseAddr(d.IP)
		if err != nil {
			d.Erreur, d.IP = "adresse IP illisible", raccourcirTexte(d.IP, 60)
			return d
		}
		d.IP = a.Unmap().WithZone("").String()
	}
	debut := q.t.Add(-duree)
	noter := func(quoi string, err error) {
		c.lectureRatee(ctx, "chronologie : "+quoi, err)
	}
	var ls []ligneChrono
	// plein : une source avait plus de lignes qu'on n'en lit. Le filtre par
	// étape vient après : sans cela, rien ne disait ce qui manque (SPEC § 625).
	plein := false
	lues := func(n int) { plein = plein || n > maxChrono }
	// Une adresse seule : ses essais sont ce qu'on cherche.
	var evs []cyber.Evenement
	if veut("connexions") {
		var err error
		evs, err = cyber.Lister(ctx, c.db, cyber.Filtre{Debut: debut, Fin: q.t, Machine: d.Machine, Adresse: d.IP, SansBruit: !d.Tout && d.IP == "", Max: maxChrono + 1})
		noter("événements", err)
		lues(len(evs))
	}
	for _, x := range evs {
		g, ok := genresChrono[x.Type]
		if !ok {
			continue // heure inhabituelle : déjà dite par « Connexion suspecte »
		}
		l := ligneChrono{Le: x.Dernier, Titre: g[0], Classe: g[1], Texte: texteChrono(q.l, x), Machine: x.Machine, IP: x.Adresse, N: x.N, Type: typeAttaque(cyber.TypeDEvenement(x.Type))}
		if x.Dernier.Sub(x.Premier) >= time.Minute {
			l.Depuis = x.Premier
		}
		ls = append(ls, l)
	}
	if f := c.opt.Flux; f != nil && f.Entrants != nil && d.IP != "" && d.Machine == "" && d.Quoi == "" {
		hs, err := f.Entrants.ParHeure(ctx, d.IP, debut, q.t, maxChrono+1)
		noter("flux bloqués", err)
		lues(len(hs))
		for _, h := range hs {
			le := time.Unix(h.Heure, 0)
			fin := le.Add(time.Hour - time.Second)
			if fin.After(q.t) {
				fin = q.t // heure en cours : pas de ligne dans le futur
			}
			ls = append(ls, ligneChrono{Le: fin, Depuis: le, Titre: "Bloquée", Classe: "c-lg", Machine: h.Nom, IP: d.IP, N: int(h.N),
				Texte: i18n.Valeur(q.l, nombreLisible(int(h.N))) + " " + accorderL(q.l, int(h.N), "paquet(s) bloqué(s)")})
		}
	}
	if c.opt.Messagerie != nil && d.IP != "" && d.Machine == "" && veut("connexions") {
		for _, s := range c.opt.Messagerie.Liste() {
			es, err := s.EchecsAdresse(ctx, d.IP, debut, q.t, maxChrono+1)
			noter("messagerie", err)
			lues(len(es))
			for _, e := range es {
				texte := i18n.Valeur(q.l, nombreLisible(e.N)) + " " + accorderL(q.l, e.N, "essai(s) raté(s)") + " · " + e.Compte
				if e.Comptes > 1 {
					texte = i18n.Valeur(q.l, nombreLisible(e.N)) + " " + accorderL(q.l, e.N, "essai(s) raté(s)") + " · " + strconv.Itoa(e.Comptes) + " " + accorderL(q.l, e.Comptes, "boîte(s) visée(s)")
				}
				x := ligneChrono{Le: time.Unix(e.Dernier, 0), Titre: "Mot de passe refusé", Classe: "c-so", Machine: s.Etat().Nom, IP: d.IP, N: e.N, Texte: strings.TrimSuffix(texte, " · "),
					Lien: cheminMail + "?" + url.Values{"serveur": {s.ID}, "vue": {"protection"}}.Encode() + "#echecs"}
				if e.Dernier-e.Premier >= 60 {
					x.Depuis = time.Unix(e.Premier, 0)
				}
				ls = append(ls, x)
			}
		}
	}
	// Alertes de CrowdSec (SPEC § 504) : du bruit, sauf pour une adresse.
	if veut("connexions") && (d.Tout || d.IP != "") {
		l, err := c.chronoCrowdsec(q, &d, debut)
		noter("CrowdSec", err)
		lues(len(l))
		ls = append(ls, l...)
	}
	if veut("alertes") {
		al, err := c.alertesChrono(ctx, q.l, debut, d.Machine, d.IP)
		noter("alertes", err)
		lues(len(al))
		ls = append(ls, al...)
	}
	if d.IP == "" && veut("changements") {
		cs, _ := c.changementsCyber(ctx, filtreChangements{depuis: debut, machine: d.Machine, portsOuverts: true, max: maxChrono + 1},
			append(slices.Clone(changements.Cyber), changements.Port)...)
		lues(len(cs))
		for _, x := range cs {
			ls = append(ls, ligneChrono{Le: x.Le, Titre: x.Titre, Classe: "c-ch", Texte: i18n.Message(q.l, x.Detail), Machine: x.Source, Lien: lienMachine(x.Source) + "#changements",
				Type: typeAttaque(cyber.TypeDeChangement(x.Genre, x.Detail))})
		}
	}
	ls = d.parEtape(ls, v)
	slices.SortStableFunc(ls, func(a, b ligneChrono) int { return b.Le.Compare(a.Le) })
	d.Coupe = plein || len(ls) > maxChrono
	ls = ls[:min(len(ls), maxChrono)]
	d.Total = len(ls)
	loc := fuseau.Load()
	for _, l := range ls {
		l.MachineInconnue = !slices.Contains(d.Machines, l.Machine)
		if a, err := netip.ParseAddr(l.IP); err == nil {
			noms, _ := c.opt.Malveillants.Chercher(a)
			l.Malveillante = len(noms) > 0
		}
		titre := jourLisibleL(q.l, l.Le.In(loc), q.t.In(loc))
		if n := len(d.Jours); n == 0 || d.Jours[n-1].Titre != titre {
			d.Jours = append(d.Jours, jourChrono{Titre: titre})
		}
		j := &d.Jours[len(d.Jours)-1]
		j.Lignes = append(j.Lignes, l)
	}
	return d
}

// parEtape : combien de lignes à chaque moment d'une attaque, et seulement
// celles du moment choisi (SPEC § 514).
func (d *donneesChrono) parEtape(ls []ligneChrono, v url.Values) []ligneChrono {
	par := map[string]int{}
	for _, l := range ls {
		if l.Type != nil {
			par[l.Type.Etape]++
		}
	}
	choix := v.Get("etape")
	for _, e := range cyber.EtapesAttaque {
		if par[e.ID] == 0 && e.ID != choix {
			continue
		}
		x := etapeChrono{EtapeAttaque: e, N: par[e.ID], Actif: e.ID == choix}
		w := url.Values{"vue": {"chronologie"}}
		for _, k := range []string{"machine", "ip", "periode", "quoi", "tout"} {
			if s := v.Get(k); s != "" {
				w.Set(k, s)
			}
		}
		if x.Actif {
			d.Etape = e.ID
		} else {
			w.Set("etape", e.ID)
		}
		x.Lien = "/cybersecurity?" + w.Encode()
		d.Etapes = append(d.Etapes, x)
	}
	if d.Etape == "" {
		return ls
	}
	return slices.DeleteFunc(ls, func(l ligneChrono) bool { return l.Type == nil || l.Type.Etape != d.Etape })
}

// alertesChrono : débuts des alertes de sécurité.
func (c *Console) alertesChrono(ctx context.Context, l i18n.Langue, debut time.Time, machine, ip string) ([]ligneChrono, error) {
	regles, err := alertes.ListerRegles(ctx, c.db)
	if err != nil {
		return nil, err
	}
	garder := []string{}
	for _, r := range regles {
		if r.Groupe == "securite" || strings.HasPrefix(r.Nom, "ParefeuInput") || strings.HasPrefix(r.Nom, "AlerteLogs") {
			garder = append(garder, r.Nom)
		}
	}
	// Les règles sont choisies par la base, avant de couper la liste : sur un
	// parc bavard, les autres alertes prenaient toute la place.
	noms, err := json.Marshal(garder)
	if err != nil {
		return nil, err
	}
	var out []ligneChrono
	err = c.parcourirLignes(ctx, `SELECT id, regle, etiquettes, active_le, resume FROM alertes WHERE active_le >= ?1
		AND (?2 = '' OR json_extract(etiquettes, '$.instance') = ?2) AND (?3 = '' OR json_extract(etiquettes, '$.adresse') = ?3)
		AND regle IN (SELECT value FROM json_each(?4))
		ORDER BY active_le DESC LIMIT ?5`, []any{debut.UnixMilli(), machine, ip, string(noms), maxChrono + 1}, func(lire func(...any) error) error {
		var id, le int64
		var regle, etq, resume string
		if err := lire(&id, &regle, &etq, &le, &resume); err != nil {
			return err
		}
		var e map[string]string
		_ = json.Unmarshal([]byte(etq), &e)
		if resume == "" {
			resume = libelleRegle(regle)
		}
		out = append(out, ligneChrono{Le: time.UnixMilli(le), Titre: "Alerte", Classe: "c-al", Texte: i18n.Message(l, resume), Machine: e["instance"],
			IP: e["adresse"], Lien: "/alerts/" + strconv.FormatInt(id, 10), Type: typeAttaque(cyber.TypeDeRegle(regle, func(n string) string { return e[n] }))})
		return nil
	})
	return out, err
}

// lienChrono : la chronologie d'une adresse ou d'une machine.
func lienChrono(machine, ip string) string {
	v := url.Values{"vue": {"chronologie"}, "periode": {"7j"}}
	if machine != "" {
		v.Set("machine", machine)
	}
	if ip != "" {
		v.Set("ip", ip)
	}
	return "/cybersecurity?" + v.Encode()
}

// malveillante : listes publiques qui connaissent cette adresse.
func (c *Console) malveillante(ip string) []string {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return nil
	}
	noms, _ := c.opt.Malveillants.Chercher(a)
	return noms
}
