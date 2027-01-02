// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"cmp"
	"context"
	"math"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/attaques"
	"mirador-stack/internal/server/changements"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/geoip"
)

// Page « Cybersécurité », suite (SPEC § 350 et 351) : tableau par machine,
// dernières connexions SSH réussies, ports ouverts, connexions ratées à
// mirador, courbes de 7 jours, compteur du menu et ligne du résumé.

const (
	joursCyber       = 7
	maxAdressesCyber = 10 // les plus insistantes ; la liste de blocage a le reste
	// Un pays ou un genre choisi sur la carte (SPEC § 510).
	maxAdressesFiltre = 100
	maxLignesCyber    = 20 // connexions montrées
	minRatesCyber     = 10 // comme l'alerte SshReussiApresEchecs (SPEC § 343)
	maxMachinesCyber  = 50 // au-delà : « voir toutes les machines »
)

// --- Connexions ratées à mirador -------------------------------------------------

const (
	maxEchecsAttente = 1000 // adresses gardées en mémoire entre deux écritures
	maxEchecsJour    = 1000 // adresses gardées par jour, les plus insistantes
)

type echecAdresse struct {
	n  int
	le int64
}

// echecsConsole : compteurs pas encore écrits. Une rafale d'essais ne coûte
// qu'une écriture par minute et par adresse.
type echecsConsole struct {
	mu      sync.Mutex
	attente map[string]echecAdresse
	ecritLe time.Time
}

// noterEchec : ligne de journal (lue par CrowdSec) et compteur de l'adresse.
func (c *Console) noterEchec(ip, nom, raison string) {
	c.journal.Warn("console : échec de connexion", "ip", ip, "utilisateur", nom, "raison", raison)
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return
	}
	ip = a.Unmap().WithZone("").String()
	c.opt.Attaques.Noter(attaques.Evenement{Genre: attaques.Mirador, IP: ip, Lieu: "Mirador", Le: c.maintenant()})
	c.echecs.mu.Lock()
	defer c.echecs.mu.Unlock()
	if c.echecs.attente == nil {
		c.echecs.attente = map[string]echecAdresse{}
	}
	x, vu := c.echecs.attente[ip]
	if vu || len(c.echecs.attente) < maxEchecsAttente {
		c.echecs.attente[ip] = echecAdresse{x.n + 1, c.maintenant().Unix()}
	}
}

// tourEchecs : écrit les compteurs (une fois par minute) et garde 7 jours.
func (c *Console) tourEchecs(ctx context.Context, t time.Time) {
	if t.Sub(c.echecs.ecritLe) < time.Minute {
		return
	}
	c.echecs.ecritLe = t
	c.ecrireEchecs(ctx, t)
}

func (c *Console) ecrireEchecs(ctx context.Context, t time.Time) {
	c.echecs.mu.Lock()
	lot := c.echecs.attente
	c.echecs.attente = nil
	c.echecs.mu.Unlock()
	if len(lot) == 0 {
		return
	}
	// Page quittée ou serveur qui s'arrête : le lot est écrit quand même.
	ctx, fin := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer fin()
	err := c.ecrireLotEchecs(ctx, lot, t)
	if err == nil {
		return
	}
	c.journal.Warn("connexions ratées : écriture impossible", "erreur", err)
	// Remis en attente, pour la minute suivante.
	c.echecs.mu.Lock()
	defer c.echecs.mu.Unlock()
	for ip, x := range c.echecs.attente {
		y, vu := lot[ip]
		if vu || len(lot) < maxEchecsAttente {
			lot[ip] = echecAdresse{x.n + y.n, max(x.le, y.le)}
		}
	}
	c.echecs.attente = lot
}

func (c *Console) ecrireLotEchecs(ctx context.Context, lot map[string]echecAdresse, t time.Time) error {
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // sans effet après Commit
	for ip, x := range lot {
		if _, err := tx.ExecContext(ctx, `INSERT INTO console_echecs(jour, ip, n, derniere) VALUES (?, ?, ?, ?)
			ON CONFLICT(jour, ip) DO UPDATE SET n = n + excluded.n, derniere = excluded.derniere`, debutJour(t), ip, x.n, x.le); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM console_echecs WHERE jour < ?1 OR (jour = ?2 AND ip IN (
		SELECT ip FROM console_echecs WHERE jour = ?2 ORDER BY n DESC, ip LIMIT -1 OFFSET ?3))`,
		debutJour(t.AddDate(0, 0, -joursCyber)), debutJour(t), maxEchecsJour); err != nil {
		return err
	}
	return tx.Commit()
}

// debutJour : minuit UTC, en secondes.
func debutJour(t time.Time) int64 { return t.Unix() / 86400 * 86400 }

// refusConsole : adresses refusées par l'interface depuis ce jour (UTC), et le
// total. ip : cette adresse seulement.
func (c *Console) refusConsole(ctx context.Context, debut, t time.Time, ip string) (l []compteLieu, total int, err error) {
	c.ecrireEchecs(ctx, t) // l'essai d'il y a dix secondes est montré aussi
	err = c.parcourirLignes(ctx, `SELECT ip, sum(n), max(derniere) FROM console_echecs WHERE jour >= ?1 AND (?2 = '' OR ip = ?2)
		GROUP BY ip ORDER BY 2 DESC, 1`, []any{debutJour(debut), ip}, func(lire func(...any) error) error {
		var x compteLieu
		err := lire(&x.Nom, &x.N, &x.Le)
		total += x.N
		if len(l) < maxLignesCyber {
			l = append(l, x)
		}
		return err
	})
	return l, total, err
}

// --- Compteur du menu ------------------------------------------------------------

// compteurCyber : points à traiter, recalculés une fois par minute au plus (le
// menu le demande toutes les 30 s sur chaque page ouverte).
type compteurCyber struct {
	mu             sync.Mutex
	expire         time.Time
	points, graves int // à traiter, dont graves
}

func (c *Console) nbCyber(ctx context.Context, t time.Time) (points, graves int) {
	c.cyberMenu.mu.Lock()
	defer c.cyberMenu.mu.Unlock()
	if t.After(c.cyberMenu.expire) {
		suivi, lectures := suivreLectures(ctx)
		p := c.lirePointsCyber(suivi, t)
		switch {
		case ctx.Err() != nil:
			// Page quittée pendant le calcul : compte incomplet, à refaire à
			// la prochaine demande. Le dernier compte complet reste montré.
		case lectures.passagere.Load():
			// Serveur occupé : dernier compte complet, nouvel essai très vite.
			c.cyberMenu.expire = t.Add(5 * time.Second)
		default:
			c.cyberMenu.points, c.cyberMenu.graves = p.NbPoints, p.Graves
			c.cyberMenu.expire = t.Add(time.Minute)
		}
	}
	return c.cyberMenu.points, c.cyberMenu.graves
}

func (c *Console) oublierCompteurCyber() {
	c.cyberMenu.mu.Lock()
	c.cyberMenu.expire = time.Time{}
	c.cyberMenu.mu.Unlock()
}

// --- Conteneurs (SPEC § 351) -------------------------------------------------------

// raisonsConteneur : étiquette « risk » de l'agent → texte.
var raisonsConteneur = map[string]string{
	"privilegie": "mode privilégié", "socket": "accès au socket Docker", "hote": "dossier de la machine en écriture", "capacites": "capacités du noyau",
}

// conteneursCyber : conteneurs avec trop de droits, bases de données de
// conteneurs ouvertes à tous, et autres ports publiés (une ligne par machine).
func (c *Console) conteneursCyber(ctx context.Context, t time.Time) (droits, bases, ouverts groupeCyber) {
	droits = groupeCyber{Gravite: "attention", Titre: "Conteneurs avec trop de droits",
		Aide: "Un conteneur piraté avec ces droits donne toute la machine. Essayer sans « privileged », sans le socket Docker (ou avec un proxy en lecture seule) et sans dossier de la machine en écriture. S'il en a besoin : « C'est voulu »."}
	bases = groupeCyber{Gravite: "attention", Titre: "Bases de données de conteneurs ouvertes à tout le réseau",
		Aide: "Docker ouvre ces ports sans passer par ufw ni firewalld. Publier sur 127.0.0.1 seulement (« 127.0.0.1:5432:5432 »), ou ne rien publier : les conteneurs du même réseau Docker se parlent sans ça."}
	ouverts = groupeCyber{Gravite: "info", Titre: "Autres ports de conteneurs ouverts à tout le réseau",
		Aide: "Docker ouvre ces ports sans passer par ufw ni firewalld. Normal pour un site ; à vérifier pour une page d'administration."}
	es, err := c.instantParc(ctx, `max by (instance, name, risk, detail) (last_over_time(node_docker_container_risk[15m]))`, t)
	c.lectureRatee(ctx, "cybersécurité : conteneurs", err)
	par, ports := map[string]*ligneCyber{}, map[string][]string{}
	for _, e := range es {
		m, nom, risque, detail := e.Etiquettes.Get("instance"), e.Etiquettes.Get("name"), e.Etiquettes.Get("risk"), e.Etiquettes.Get("detail")
		if m == "" || nom == "" {
			continue
		}
		if risque == "port" {
			var autres []string
			for _, p := range strings.Split(detail, ", ") {
				public, prive, _ := strings.Cut(strings.TrimSuffix(p, "/tcp"), ":")
				if service := portsSensibles[prive]; service != "" {
					bases.Lignes = append(bases.Lignes, ligneCyber{Cle: "ct-port|" + m + "|" + nom + "|" + public, Machine: m, Objet: nom,
						Texte: service + " · tcp/" + public, Lien: lienMachine(m), Voir: "Voir la machine"})
				} else if public != "" {
					autres = append(autres, public)
				}
			}
			if len(autres) > 0 {
				ports[m] = append(ports[m], nom+" ("+strings.Join(autres, ", ")+")")
			}
			continue
		}
		raison := raisonsConteneur[risque]
		if raison == "" {
			continue // agent plus récent que le serveur
		}
		k := m + "|" + nom
		if par[k] == nil {
			par[k] = &ligneCyber{Machine: m, Objet: nom, Lien: lienMachine(m), Voir: "Voir la machine"}
		}
		par[k].Raisons = append(par[k].Raisons, raisonCyber{raison, detail})
	}
	for k, l := range par {
		slices.SortFunc(l.Raisons, func(a, b raisonCyber) int { return cmp.Compare(a.Texte+a.Detail, b.Texte+b.Detail) })
		// Un droit de plus que ceux acceptés : le point revient.
		var liste strings.Builder
		for _, r := range l.Raisons {
			liste.WriteString("|" + r.Texte + " " + r.Detail)
		}
		l.entiere = "ct|" + k + liste.String()
		l.Cle = coupeCle(l.entiere)
		l.ClePartout = coupeCle(prefixePartout + l.Objet + liste.String())
		droits.Lignes = append(droits.Lignes, *l)
	}
	for m, l := range ports {
		slices.Sort(l)
		reste := ""
		if len(l) > 20 {
			l, reste = l[:20], " …"
		}
		ouverts.Lignes = append(ouverts.Lignes, ligneCyber{Machine: m, Texte: strings.Join(l, ", ") + reste, Lien: lienMachine(m), Voir: "Voir la machine"})
	}
	return droits, bases, ouverts
}

// coupeCle : clé d'un point accepté, 200 octets au plus (voir postCyber).
func coupeCle(s string) string { return flotte.CouperCleCyber(s) }

// --- Tableau par machine -----------------------------------------------------------

type machineCyber struct {
	Nom           string
	SSH           string // texte français ; vide : inconnu
	ClasseSSH     string
	PareFeu       string
	ClassePF      string
	Majs, Failles int
	MajsConnues   bool
	Ports         int
	PortsConnus   bool
	Conteneurs    int
	Bilan         *bilanMachine // nil : pas de note
	Rang          int           // plus grand : plus exposée
}

// machinesCyber : une ligne par machine dont mirador sait quelque chose, la
// plus exposée d'abord. Les points déjà calculés donnent SSH et conteneurs.
func (c *Console) machinesCyber(ctx context.Context, t time.Time) []machineCyber {
	accepte := clesAcceptees(c.lireCyberAcceptes(ctx))
	ms, err := c.machines(ctx)
	c.lectureRatee(ctx, "cybersécurité : machines", err)
	par := map[string]*machineCyber{}
	for _, m := range ms {
		if m.Statut == "approuvee" {
			par[m.Nom] = &machineCyber{Nom: m.Nom}
		}
	}
	connue := map[string]bool{}
	pour := func(expr string, f func(*machineCyber, float64)) {
		for nom, v := range c.parEtiquette(ctx, expr, t, "instance") {
			if m := par[nom]; m != nil {
				connue[nom] = true
				f(m, v)
			}
		}
	}
	for _, s := range c.sshdParMachine(ctx, t) {
		m := par[s.machine]
		if m == nil {
			continue
		}
		connue[s.machine] = true
		m.SSH, m.ClasseSSH = "clé seulement", "ok"
		if s.cle != "" {
			m.SSH, m.ClasseSSH = s.court, s.gravite
			if accepte[s.cle] {
				m.ClasseSSH = "" // « C'est voulu » : montré, plus signalé
			}
		}
		m.Rang += map[string]int{"erreur": 100, "attention": 20}[m.ClasseSSH]
	}
	pour(`max by (instance) (last_over_time(node_firewall_input_policy_drop[1h]))`, func(m *machineCyber, v float64) {
		m.PareFeu, m.ClassePF = "fermé par défaut", "ok"
		if v == 0 {
			m.PareFeu, m.ClassePF = "ouvert par défaut", "attention"
			m.Rang += 30
		}
	})
	pour(exprPaquetsSecurite, func(m *machineCyber, v float64) {
		m.Majs, m.MajsConnues = int(v), true
		m.Rang += min(m.Majs, 15)
	})
	pour(`count by (instance) (count by (instance, port) (last_over_time(mirador_port_ecoute{adresse="*"}[15m])))`, func(m *machineCyber, v float64) {
		m.Ports, m.PortsConnus = int(v), true
	})
	pour(`count by (instance) (count by (instance, name) (last_over_time(node_docker_container_risk{risk!="port"}[15m])))`, func(m *machineCyber, v float64) {
		m.Conteneurs = int(v)
		m.Rang += min(m.Conteneurs*5, 25)
	})
	for _, l := range c.faillesCyber(ctx, t).Lignes {
		if m := par[l.Machine]; m != nil {
			connue[l.Machine] = true
			m.Failles++
			m.Rang += 100
		}
	}
	var out []machineCyber
	for nom := range connue {
		out = append(out, *par[nom])
	}
	slices.SortFunc(out, func(a, b machineCyber) int {
		return cmp.Or(cmp.Compare(b.Rang, a.Rang), cmp.Compare(b.Ports, a.Ports), cmp.Compare(a.Nom, b.Nom))
	})
	return out
}

// --- Connexions SSH réussies ---------------------------------------------------------

type connexionCyber struct {
	Machine, IP, Utilisateur string
	Premiere, Derniere       int64

	Pays     string
	Reseau   geoip.Reseau
	Nouvelle bool // jamais vue sur la machine depuis 90 jours
	Connue   bool // adresse déclarée « connue »
	Listes   []string
	Rates    int // essais ratés depuis hier, minRatesCyber ou plus
}

// connexionsCyber : les dernières connexions SSH réussies depuis Internet
// (les adresses du réseau local ne sont pas gardées).
func (c *Console) connexionsCyber(ctx context.Context, t time.Time) []connexionCyber {
	var out []connexionCyber
	err := c.parcourirLignes(ctx, `SELECT machine, adresse, utilisateur, premiere, derniere, nouvelle_jusqua FROM ssh_adresses
		ORDER BY derniere DESC, machine LIMIT ?`, []any{maxLignesCyber}, func(lire func(...any) error) error {
		var x connexionCyber
		var jusqua int64
		err := lire(&x.Machine, &x.IP, &x.Utilisateur, &x.Premiere, &x.Derniere, &jusqua)
		x.Nouvelle = jusqua > t.Unix()
		out = append(out, x)
		return err
	})
	c.lectureRatee(ctx, "cybersécurité : connexions SSH", err)
	connues, err := flotte.ListerSSHConnues(ctx, c.db)
	c.lectureRatee(ctx, "cybersécurité : adresses SSH connues", err)
	var ips []string
	for _, x := range out {
		ips = append(ips, x.IP)
	}
	noms := c.reseauxDe(ips)
	for i := range out {
		x := &out[i]
		x.Pays, x.Reseau, x.Listes = paysDeTexte(c, x.IP), noms[x.IP], c.malveillante(x.IP)
		if a, err := netip.ParseAddr(x.IP); err == nil && flotte.Connue(connues, x.Machine, a) {
			x.Connue, x.Nouvelle = true, false
		} else if f := c.opt.Flux; f != nil && f.SSH != nil {
			n, err := f.SSH.Echecs(ctx, t.AddDate(0, 0, -1), x.IP)
			c.lectureRatee(ctx, "cybersécurité : essais ratés", err)
			if n >= minRatesCyber {
				x.Rates = n
			}
		}
	}
	return out
}

// reseauxDe : hébergeur de chaque adresse (vide si la base n'est pas lue).
func (c *Console) reseauxDe(ips []string) map[string]geoip.Reseau {
	out := map[string]geoip.Reseau{}
	if !c.etatReseaux().Prete {
		return out
	}
	var l []netip.Addr
	for _, x := range ips {
		if a, err := netip.ParseAddr(x); err == nil {
			l = append(l, a)
		}
	}
	for a, n := range c.opt.Reseaux.NomsReseaux(l) {
		out[a.String()] = n
	}
	return out
}

// --- Changements et courbes ------------------------------------------------------------

// filtreChangements : changements voulus ; le tri est fait par la base, avant
// de couper la liste.
type filtreChangements struct {
	depuis       time.Time
	machine      string // vide : toutes
	portsOuverts bool   // changements de port : les ouvertures seulement
	max          int
}

// changementsCyber : ces types, le plus récent d'abord (max lignes), et
// combien il y en a en tout.
func (c *Console) changementsCyber(ctx context.Context, f filtreChangements, types ...string) (ls []ligneChangement, total int) {
	for _, typ := range types {
		debutDetail := ""
		if f.portsOuverts && typ == changements.Port {
			debutDetail = "Port ouvert"
		}
		cs, n, err := changements.ListerChoix(ctx, c.db, changements.Choix{Type: typ, Machine: f.machine, DebutDetail: debutDetail, Depuis: f.depuis, Max: f.max})
		c.lectureRatee(ctx, "cybersécurité : changements", err)
		total += n
		for _, x := range cs {
			ls = append(ls, ligneChangement{Le: x.Le, Titre: changements.Titre(x.Type), Classe: classeChangement(x.Type), Detail: x.Detail, Source: x.Machine, Genre: x.Type, Nombre: 1})
		}
	}
	slices.SortStableFunc(ls, func(a, b ligneChangement) int { return b.Le.Compare(a.Le) })
	return ls[:min(len(ls), f.max)], total
}

// courbeCyber : total de sept jours, somme d'hier et d'aujourd'hui, et hier
// comparé aux jours d'avant (SPEC § 364 : une phrase, à la place des barres).
type courbeCyber struct {
	Barres        []barreJour
	Total, Depuis int
	Hier          int
	Compare       bool // au moins un jour mesuré avant hier
	Ecart         int  // hier par rapport à la moyenne des jours d'avant (%)
}

// Forte : au moins moitié plus que d'habitude.
func (k courbeCyber) Forte() bool { return k.Compare && k.Ecart >= 50 }

func courbeDe(parJour map[string]int64, t time.Time) (k courbeCyber) {
	k.Barres = barresN(parJour, t, joursCyber)
	for i, b := range k.Barres {
		k.Total += b.N
		if i >= joursCyber-2 {
			k.Depuis += b.N
		}
	}
	// Moyenne depuis le premier jour mesuré : une installation récente ne
	// compte pas de jours vides. Ce premier jour ne compte pas non plus : mesuré
	// depuis le soir, il ferait croire à une forte hausse le lendemain.
	premier := slices.IndexFunc(k.Barres, func(b barreJour) bool { return b.N > 0 })
	somme, jours := 0, 0
	for i, b := range k.Barres {
		switch {
		case i == joursCyber-2:
			k.Hier = b.N
		case i < joursCyber-2 && premier >= 0 && (i > premier || premier == 0):
			somme, jours = somme+b.N, jours+1
		}
	}
	if somme > 0 {
		k.Compare = true
		k.Ecart = int(math.Round(100 * (float64(k.Hier)*float64(jours)/float64(somme) - 1)))
	}
	return k
}

// courbesCyber : connexions SSH ratées et paquets bloqués, jour par jour.
// Toutes les adresses sont comptées, pas seulement celles du tableau.
func (c *Console) courbesCyber(ctx context.Context, t time.Time) (ssh, flux courbeCyber) {
	f := c.opt.Flux
	if f == nil {
		return
	}
	debut := time.Unix(debutJour(t.AddDate(0, 0, 1-joursCyber)), 0)
	if f.SSH != nil {
		l, err := f.SSH.ParJour(ctx, debut)
		c.lectureRatee(ctx, "cybersécurité : SSH par jour", err)
		ssh = courbeDe(l, t)
	}
	if f.Entrants != nil {
		l, err := f.Entrants.ParJour(ctx, debut, t)
		c.lectureRatee(ctx, "cybersécurité : flux par jour", err)
		flux = courbeDe(l, t)
	}
	return ssh, flux
}

// --- Résumé de la semaine -----------------------------------------------------------------

// ligneResumeSecurite : points graves en ce moment, connexions SSH ratées et
// changements de la semaine. Vide s'il n'y a rien à dire ; une lecture ratée est
// dite, elle compterait pour zéro point (SPEC § 625).
func (c *Console) ligneResumeSecurite(ctx context.Context, debut, fin time.Time, l i18n.Langue) string {
	ctx, lectures := suivreLectures(ctx)
	var parts []string
	ajouter := func(n int, texte string) {
		if n > 0 {
			parts = append(parts, i18n.Valeur(l, nombreLisible(n))+" "+accorderL(l, n, texte))
		}
	}
	ajouter(c.lirePointsCyber(ctx, fin).Graves, "point(s) grave(s) à traiter")
	_, nbChange := c.changementsCyber(ctx, filtreChangements{depuis: debut, max: 1}, changements.Cyber...)
	ajouter(nbChange, "changement(s) de comptes, droits ou fichiers sensibles")
	ssh, _ := c.courbesCyber(ctx, fin)
	ajouter(ssh.Total, "connexion(s) SSH ratée(s)")
	if _, n, err := c.refusConsole(ctx, debutAttaques(true, fin), fin, ""); err == nil && n >= 10 { // moins : fautes de frappe
		ajouter(n, "connexion(s) ratée(s) à Mirador")
	}
	if lectures.ratee.Load() {
		parts = append(parts, i18n.T(l, "une partie n'a pas pu être lue"))
	}
	if len(parts) == 0 {
		return ""
	}
	return i18n.T(l, "🛡️ Cybersécurité :") + " " + strings.Join(parts, " · ")
}

// --- Réglages du serveur SSH ------------------------------------------------------------------

type sshdMachine struct {
	machine, cle, court, gravite string // cle vide : clé seulement, rien à dire ; sinon le plus grave
	mdp, vide, root              bool   // mots de passe acceptés ; et vides ; et pour root
}

// sshdParMachine : réglage du serveur SSH de chaque machine (SPEC § 347).
// Changé depuis moins d'une heure : deux séries, la plus récente compte.
func (c *Console) sshdParMachine(ctx context.Context, t time.Time) []sshdMachine {
	es, err := c.instantParc(ctx, `topk by (instance) (1, max by (instance, root, mot_de_passe, mot_de_passe_vide) (max_over_time(timestamp(mirador_sshd_info)[1h:5m])))`, t)
	c.lectureRatee(ctx, "cybersécurité : réglages SSH", err)
	var out []sshdMachine
	vus := map[string]bool{}
	for _, e := range es {
		m := e.Etiquettes.Get("instance")
		if m == "" || vus[m] {
			continue
		}
		vus[m] = true
		x := sshdMachine{machine: m, mdp: e.Etiquettes.Get("mot_de_passe") == "oui"}
		x.vide = x.mdp && e.Etiquettes.Get("mot_de_passe_vide") == "oui"
		x.root = x.mdp && e.Etiquettes.Get("root") == "yes"
		switch {
		case !x.mdp:
		case x.vide:
			x.cle, x.court, x.gravite = "ssh-vide|"+m, "mot de passe vide accepté", "erreur"
		case x.root:
			x.cle, x.court, x.gravite = "ssh-root|"+m, "root par mot de passe", "erreur"
		default:
			x.cle, x.court, x.gravite = "ssh-mdp|"+m, "mot de passe accepté", "attention"
		}
		out = append(out, x)
	}
	return out
}
