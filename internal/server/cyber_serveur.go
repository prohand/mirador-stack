// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"cmp"
	"context"
	"maps"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/annonces"
	"mirador-stack/internal/server/attaques"
	"mirador-stack/internal/server/console"
	"mirador-stack/internal/server/crowdsec"
	"mirador-stack/internal/server/cyber"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/heuresure"
	"mirador-stack/internal/server/messagerie"
	"mirador-stack/internal/server/portsinternet"
)

// Branchements des événements de sécurité (SPEC § 352 à 360) : ce que les
// agents signalent devient une ligne de la chronologie, et une connexion est
// jugée suspecte ou non.

// echecsSuspects : comme l'alerte SshReussiApresEchecs (SPEC § 343).
const echecsSuspects = 10

// apresSSH : connexion SSH réussie signalée par un agent (« admin ·
// publickey »), après son enregistrement.
func (s *Serveur) apresSSH(ctx context.Context, machine string, e protocole.EvenementAgent, t time.Time) {
	compte, methode, _ := strings.Cut(e.Texte, " · ")
	horaire, err := cyber.NoterHeure(ctx, s.db, machine, compte, t.In(console.Fuseau()))
	if err != nil {
		s.journal.Warn("heures des connexions SSH", "erreur", err)
	}
	s.entree(ctx, cyber.SSHOK, machine, e.Objet, compte, methode, horaire, t)
	s.annonces.Dire(annonces.Evenements, machine)
}

// apresBureau : bureau à distance ouvert sur un Windows.
func (s *Serveur) apresBureau(machine, adresse, compte string, le time.Time) {
	ctx, annuler := context.WithTimeout(context.Background(), 10*time.Second)
	defer annuler()
	s.entree(ctx, "", machine, adresse, compte, "", false, le)
}

// entree : garde la connexion, et la marque suspecte s'il y a une raison.
func (s *Serveur) entree(ctx context.Context, typ, machine, adresse, compte, detail string, horaire bool, t time.Time) {
	a, err := netip.ParseAddr(adresse)
	if err == nil {
		a = a.Unmap().WithZone("")
		adresse = a.String()
	}
	x := cyber.Evenement{Machine: machine, Adresse: adresse, Compte: compte, Dernier: t}
	if typ != "" {
		x.Type, x.Detail = typ, detail
		s.evenements.Noter(x)
	}
	var raisons []string
	if horaire {
		x.Type, x.Detail = cyber.Horaire, ""
		s.evenements.Noter(x)
		raisons = append(raisons, cyber.RaisonHoraire)
	}
	if err == nil && !flotte.AdresseLocale(a) {
		connues, err := flotte.ListerSSHConnues(ctx, s.db)
		if err != nil {
			s.journal.Warn("adresses SSH connues", "erreur", err)
		}
		if !flotte.Connue(connues, machine, a) {
			raisons = append(raisons, s.raisonsAdresse(ctx, machine, a, t)...)
		}
	}
	if len(raisons) > 0 {
		x.Type, x.Detail = cyber.Entree, strings.Join(raisons, ", ")
		s.evenements.Noter(x)
	}
}

func (s *Serveur) raisonsAdresse(ctx context.Context, machine string, a netip.Addr, t time.Time) (out []string) {
	var jusqua int64
	_ = s.db.QueryRowContext(ctx, `SELECT nouvelle_jusqua FROM ssh_adresses WHERE machine = ? AND adresse = ?`, machine, a.String()).Scan(&jusqua) // absente : 0
	if jusqua > t.Unix() {
		out = append(out, cyber.RaisonNouvelle)
	}
	n := 0
	if s.flux != nil && s.flux.SSH != nil {
		n, _ = s.flux.SSH.Echecs(ctx, t.Add(-24*time.Hour), a.String())
	}
	if m, err := cyber.EchecsRecents(ctx, s.db, a.String(), t.Add(-24*time.Hour)); err == nil {
		n += m
	}
	if n >= echecsSuspects {
		out = append(out, cyber.RaisonEchecs)
	}
	if noms, _ := s.malveillants.Chercher(a); len(noms) > 0 {
		out = append(out, cyber.RaisonListe)
	}
	return out
}

// apresSortie : une machine a joint (ou voulu joindre) cette adresse, vu par
// un pare-feu qui journalise les sorties (SPEC § 357).
func (s *Serveur) apresSortie(pareFeu string, f protocole.FluxBloque, t time.Time) {
	noms, sortie := s.malveillants.Chercher(f.IP)
	if !sortie {
		return
	}
	d := f.Proto
	if f.Port > 0 {
		d += "/" + strconv.Itoa(f.Port)
	}
	if f.Source.IsValid() {
		d = f.Source.WithZone("").String() + " → " + d
	}
	s.evenements.Noter(cyber.Evenement{Type: cyber.Sortie, Machine: pareFeu, Adresse: f.IP.WithZone("").String(),
		Detail: d + " · " + strings.Join(noms, ", "), N: f.N, Dernier: t})
}

// apresAttaquesWeb : requêtes d'attaque comptées par un agent (SPEC § 355).
func (s *Serveur) apresAttaquesWeb(machine string, l []protocole.AttaqueWeb, t time.Time) {
	for _, a := range l {
		x := cyber.Evenement{Type: cyber.WebAttaque, Machine: machine, N: a.N, Dernier: t,
			Detail: a.Genre + " · " + a.Site + a.Chemin + " · " + strconv.Itoa(a.Code)}
		if ip, err := netip.ParseAddr(a.Client); err == nil {
			x.Adresse = ip.Unmap().String()
		}
		s.evenements.Noter(x)
		s.attaques.Noter(attaques.Evenement{Genre: attaques.Web, IP: x.Adresse, Lieu: a.Site, Detail: a.Genre, N: a.N, Le: t})
		if a.Servi {
			x.Type, x.Detail = cyber.WebServi, a.Site+a.Chemin
			s.evenements.Noter(x)
		}
	}
}

// apresRefusMail : mot de passe de messagerie refusé, pour le direct (SPEC § 510).
func (s *Serveur) apresRefusMail(r messagerie.MotRefuse) {
	s.attaques.Noter(attaques.Evenement{Genre: attaques.Messagerie, IP: r.IP, Lieu: r.Serveur, Detail: r.Service, Le: r.Le})
}

// apresAlertesCrowdsec : alertes nouvelles, pour le direct. Un balayage de
// ports a été arrêté par le pare-feu, un bannissement à la main n'est pas une
// attaque.
func (s *Serveur) apresAlertesCrowdsec(l []crowdsec.Alerte) {
	for _, a := range l {
		if !a.Simulee && !crowdsec.DuPareFeu(a.Scenario) && !crowdsec.ALaMain(a.Scenario) {
			s.attaques.Noter(attaques.Evenement{Genre: attaques.CrowdSec, IP: a.Valeur, Lieu: a.Machine, Detail: a.Scenario, Banni: a.Bannie, Cle: a.ID, Le: time.Unix(a.Fin, 0)})
		}
	}
}

// ajoutsCyber : séries des règles « securite » venues des événements.
func (s *Serveur) ajoutsCyber(ctx context.Context, t time.Time, ajout func(nom string, v float64, etq ...string)) {
	s.evenements.Ecrire(ctx, t)
	lister := func(typ string, f func(cyber.Evenement)) {
		l, err := cyber.Lister(ctx, s.db, cyber.Filtre{Debut: t.Add(-24 * time.Hour), Fin: t, Types: []string{typ}, Max: maxSeriesCyber})
		if err != nil {
			s.journal.Warn("événements de sécurité illisibles", "erreur", err)
		}
		vus := map[cyber.Evenement]bool{}
		for _, x := range l {
			k := cyber.Evenement{Machine: x.Machine, Adresse: x.Adresse, Compte: x.Compte, Detail: x.Detail}
			if !vus[k] { // une série par événement, pas par tranche de 10 minutes
				vus[k] = true
				f(x)
			}
		}
	}
	connues, err := flotte.ListerSSHConnues(ctx, s.db)
	if err != nil {
		s.journal.Warn("adresses SSH connues", "erreur", err)
	}
	connue := func(x cyber.Evenement) bool { // « C'est moi » depuis
		a, err := netip.ParseAddr(x.Adresse)
		return err == nil && flotte.Connue(connues, x.Machine, a)
	}
	lister(cyber.Horaire, func(x cyber.Evenement) {
		if connue(x) {
			return
		}
		ajout(cyber.MetriqueHoraire, 1, "instance", x.Machine, "utilisateur", x.Compte, "adresse", x.Adresse)
	})
	lister(cyber.Sortie, func(x cyber.Evenement) {
		ajout(cyber.MetriqueSortie, 1, "instance", x.Machine, "adresse", x.Adresse, "detail", x.Detail)
	})
	servis := map[string]bool{}
	lister(cyber.WebServi, func(x cyber.Evenement) {
		if k := x.Machine + "\x00" + x.Detail; !servis[k] {
			servis[k] = true
			ajout(cyber.MetriqueWebServi, 1, "instance", x.Machine, "detail", x.Detail)
		}
	})
	lister(cyber.JournalVide, func(x cyber.Evenement) {
		ajout(cyber.MetriqueWinVide, 1, "instance", x.Machine, "utilisateur", x.Compte)
	})
	bloquee := func(string) (b console.BlocageAdresse, oui bool) { return }
	if s.console != nil {
		bloquee = s.console.Blocages(ctx, t)
	}
	passent := map[[2]string]int{}
	for typ, nom := range map[string]string{cyber.WebAttaque: cyber.MetriqueWebRafale, cyber.WinRate: cyber.MetriqueWinRate} {
		l, err := cyber.Somme(ctx, s.db, typ, t.Add(-time.Hour), 20, 100)
		if err != nil {
			s.journal.Warn("événements de sécurité illisibles", "erreur", err)
		}
		for _, x := range l {
			if x.Adresse == "" {
				x.Adresse = "-"
			}
			// Adresse bloquée (SPEC § 609) : ce qu'elle a fait avant ne compte
			// plus, l'alerte se ferme. Ce qui passe encore a sa propre règle.
			if b, oui := bloquee(x.Adresse); oui {
				n, err := cyber.ApresBlocage(ctx, s.db, typ, x.Machine, x.Adresse, b.Depuis, t, b.Crowdsec)
				if err != nil {
					s.journal.Warn("événements de sécurité illisibles", "erreur", err)
				}
				x.N = 0
				passent[[2]string{x.Machine, x.Adresse}] += n
			}
			ajout(nom, float64(x.N), "instance", x.Machine, "adresse", x.Adresse)
		}
	}
	for k, n := range passent {
		ajout(cyber.MetriqueInefficace, float64(n), "instance", k[0], "adresse", k[1])
	}
	if s.flux != nil && s.flux.SSH != nil { // SPEC § 516
		for nom, lire := range map[string]func(context.Context, time.Time) (map[string]int, error){
			cyber.MetriqueSSH: s.flux.SSH.Attaques, cyber.MetriqueSSHLente: s.flux.SSH.AttaquesLentes} {
			l, err := lire(ctx, t)
			if err != nil {
				s.journal.Warn("attaques sur SSH", "erreur", err)
			}
			for _, machine := range slices.Sorted(maps.Keys(l))[:min(len(l), maxSeriesCyber)] {
				ajout(nom, float64(l[machine]), "instance", machine)
			}
		}
	}
	suites, err := cyber.Suites(ctx, s.db, t)
	if err != nil {
		s.journal.Warn("suites suspectes", "erreur", err)
	}
	for _, x := range suites {
		if connue(cyber.Evenement{Machine: x.Machine, Adresse: x.Adresse}) {
			continue
		}
		ajout(cyber.MetriqueSuite, float64(len(x.Etapes)), "instance", x.Machine, "adresse", x.Adresse, "utilisateur", x.Compte,
			"raison", x.Raisons, "detail", x.Etapes[0])
	}
	for _, d := range s.logAlertes.Depassements(t) {
		ajout(cyber.MetriqueLogs, float64(d.N), "instance", d.Machine, "nom", d.Regle, "gravite", d.Gravite, "duree", strconv.Itoa(d.Minutes)+" min")
	}
}

// portsEnEcoute : ports TCP ouverts sur toutes les adresses d'une machine du
// parc, essayés en plus de la liste (SPEC § 367).
func (s *Serveur) portsEnEcoute(ctx context.Context) (out []int) {
	es, err := alertes.NouveauLecteur(s.met.Requetes(), s.journal).Instant(ctx, `count by (port) (last_over_time(mirador_port_ecoute{adresse="*"}[15m]))`, heuresure.Maintenant())
	if err != nil {
		s.journal.Warn("ports vus d'Internet : ports en écoute", "erreur", err)
	}
	slices.SortFunc(es, func(a, b alertes.Echantillon) int { // les plus répandus d'abord
		return cmp.Or(cmp.Compare(b.Valeur, a.Valeur), cmp.Compare(a.Etiquettes.Get("port"), b.Etiquettes.Get("port")))
	})
	for _, e := range es {
		if n, err := strconv.Atoi(e.Etiquettes.Get("port")); err == nil {
			out = append(out, n)
		}
	}
	return out
}

// ajoutsPortsInternet : ports ouverts depuis moins d'un jour, pour l'alerte
// PortInternetNouveau (SPEC § 367).
func (s *Serveur) ajoutsPortsInternet(ctx context.Context, t time.Time, ajout func(nom string, v float64, etq ...string)) {
	m, err := portsinternet.Resultats(ctx, s.db)
	if err != nil {
		s.journal.Warn("ports vus d'Internet", "erreur", err)
	}
	accepte, err := console.PortsAcceptes(ctx, s.db)
	if err != nil {
		s.journal.Warn("ports vus d'Internet : points acceptés", "erreur", err)
	}
	for a, r := range m {
		for _, p := range r.Ouverts() {
			if p.Nouveau(t) && !accepte(a, p.Port) {
				ajout(portsinternet.Metrique, 1, "adresse", a, "port", strconv.Itoa(p.Port), "service", portsinternet.ServiceDe(p.Port).Nom)
			}
		}
	}
}

// ajoutsTraces : traces de piratage pas acceptées, pour les règles
// TraceDePiratage et ProgrammeEfface (SPEC § 512).
func (s *Serveur) ajoutsTraces(ctx context.Context, lire func(expr string) ([]alertes.Echantillon, error), ajout func(nom string, v float64, etq ...string)) {
	l := cyber.Traces(func(expr string) []alertes.Echantillon {
		es, err := lire(expr)
		if err != nil {
			s.journal.Warn("traces de piratage", "erreur", err)
		}
		return es
	})
	if len(l) == 0 {
		return
	}
	accepte, err := console.TracesAcceptees(ctx, s.db)
	if err != nil {
		s.journal.Warn("traces de piratage : points acceptés", "erreur", err)
	}
	// Les plus graves d'abord pour chaque machine (ordre de cyber.Traces) ; une
	// machine bavarde ne prend pas la place des autres.
	vus, par := map[[3]string]bool{}, map[string]int{}
	for _, x := range l {
		k := [3]string{x.Machine, x.Genre, x.Detail()}
		if vus[k] || accepte(x.Cle()) || par[x.Machine] >= maxSeriesMachine {
			continue // même programme sous deux comptes : une seule série
		}
		vus[k] = true
		par[x.Machine]++
		ajout(cyber.MetriqueTrace, 1, "instance", x.Machine, "genre", x.Genre, "detail", x.Detail())
	}
}
