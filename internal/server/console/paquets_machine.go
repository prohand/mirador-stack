// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"math"
	"regexp"
	"sort"
	"strings"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/cve"
	"mirador-stack/internal/server/flotte"
)

// Bloc « Paquets à mettre à jour » de la page d'une machine (SPEC.md
// § 42.3, idée reprise de Beszel le 17/11 : idée seulement). L'agent
// (à partir de la prochaine version) envoie un paquet par série apt_upgrade_package{package,
// from, to, security}, 200 au plus ; les plus anciens n'envoient que le
// nombre (apt_upgrades_pending). Coût : 4 requêtes instantanées à
// l'ouverture de la page.

type lignePaquet struct {
	Nom, Avant, Apres string
	Securite          bool
	Source            string // paquet source (agents 0.19 ou plus, paquets de sécurité)
	// Failles corrigées (OSV.dev, SPEC § 248.7) : Verifie faux tant que la
	// mise à jour n'a pas été demandée ; Failles : 20 premières, la plus
	// grave d'abord ; NbFailles : toutes.
	Verifie    bool
	ErreurCVE  string
	Failles    []failleVue
	NbFailles  int
	Pire       string // gravité la plus forte (faible… critique)
	ClassePire string
	Exploites  int // failles déjà utilisées par des attaquants (SPEC § 344)
}

// failleVue : une CVE corrigée, avec le lien vers la fiche de la distribution.
type failleVue struct {
	CVE, Lien, Gravite, Classe string
	Score                      float64
	Exploitee, Rancon          bool
}

// maxFaillesLigne : CVE listées par paquet (le noyau en corrige des centaines).
const maxFaillesLigne = 20

// classeGravite : couleur de la pastille d'une gravité.
func classeGravite(g string) string {
	switch g {
	case cve.Critique, cve.Haute:
		return "erreur"
	case cve.Moyenne:
		return "attention"
	case cve.Faible:
		return "info"
	}
	return ""
}

// ajouterFailles : failles corrigées par chaque mise à jour de sécurité de
// la machine (lues en base : rien n'est demandé dehors à l'ouverture).
func (c *Console) ajouterFailles(ctx context.Context, v *vuePaquets, nom string, t time.Time) {
	ech, err := c.instant(ctx, `last_over_time(node_os_info{instance="`+nom+`"}[2h])`, t)
	if err != nil || len(ech) == 0 {
		return
	}
	eco := cve.Ecosysteme(ech[0].Etiquettes.Get("id"), ech[0].Etiquettes.Get("version_id"))
	if eco == "" {
		return
	}
	v.CVE = true
	var cles []cve.Cle
	for _, l := range v.Lignes {
		if l.Securite {
			cles = append(cles, cve.CleDe(eco, l.Nom, l.Source, l.Avant, l.Apres))
		}
	}
	res, err := cve.Lire(ctx, c.db, cles)
	if err != nil {
		return
	}
	lien := "https://security-tracker.debian.org/tracker/"
	if strings.HasPrefix(eco, "Ubuntu:") {
		lien = "https://ubuntu.com/security/"
	}
	for i, l := range v.Lignes {
		if !l.Securite {
			continue
		}
		r, ok := res[cve.CleDe(eco, l.Nom, l.Source, l.Avant, l.Apres)]
		if !ok {
			continue
		}
		l.Verifie, l.ErreurCVE, l.NbFailles, l.Pire = true, r.Erreur, len(r.Failles), r.Pire
		l.ClassePire, l.Exploites = classeGravite(r.Pire), r.Exploites
		for _, f := range r.Failles[:min(len(r.Failles), maxFaillesLigne)] {
			l.Failles = append(l.Failles, failleVue{CVE: f.CVE, Lien: lien + f.CVE, Gravite: f.Gravite, Classe: classeGravite(f.Gravite), Score: f.Score,
				Exploitee: f.Exploitee, Rancon: f.Rancon})
		}
		v.Lignes[i] = l
	}
}

type vuePaquets struct {
	Lignes []lignePaquet
	// Nouveaux : paquets que la mise à jour installerait (pas encore
	// installés : noyau, dépendance), montrés à part (retour du 25/11).
	Nouveaux    []lignePaquet
	Nombre      int  // apt_upgrades_pending
	NbSecurite  int  // apt_upgrades_security_pending
	Redemarrage bool // node_reboot_required
	SansCompte  bool // nombre de paquets non reçu (Nombre : 0 ne veut pas dire « à jour »)
	SansListe   bool // pas de liste reçue (voir Echec, AgentRecent)
	// Retour du 25/11 (SPEC § 127) : le message « agent trop ancien » était
	// faux. Echec : motif du dernier calcul raté (envoyé par l'agent) ;
	// AgentRecent : l'agent envoie l'heure de ses calculs (sait faire la
	// liste) ; Calcule : âge du dernier calcul réussi (« 9 h »).
	Echec       string
	AgentRecent bool
	Calcule     string
	Tronquee    bool // plus de paquets que de lignes reçues
	Ouvrir      bool // ouvert d'office (alerte de mises à jour de sécurité en cours)
	CVE         bool // colonne « Failles corrigées » (réglage activé, Debian/Ubuntu)
	// Outil : apt, dnf ou zypper ; Lecture : commande de lecture de l'agent ;
	// Commande : mise à jour à lancer sur la machine (SPEC § 391).
	Outil, Lecture, Commande string
}

// lecturesPaquets : commande lancée par l'agent pour lire la liste, par outil.
var lecturesPaquets = map[string]string{"apt": "apt-get --simulate dist-upgrade", "dnf": "dnf check-update", "zypper": "zypper list-updates"}

// Identifiants de /etc/os-release (id et id_like) des systèmes sans apt.
var (
	systemesZypper = regexp.MustCompile(`suse| sles`)
	systemesDnf    = regexp.MustCompile(` (fedora|rhel|centos|rocky|almalinux|ol|amzn) `)
)

// outilPaquets : gestionnaire de paquets de la machine, d'après les versions
// reçues, sinon d'après son système (node_os_info), sinon apt.
func (c *Console) outilPaquets(ctx context.Context, nom string, versions []string, t time.Time) string {
	if g := gestionnaireDe(versions...); g != "apt" {
		return g
	}
	ech, err := c.instant(ctx, `last_over_time(node_os_info{instance="`+nom+`"}[2h])`, t)
	if err != nil || len(ech) == 0 {
		return "apt"
	}
	sys := " " + ech[0].Etiquettes.Get("id") + " " + ech[0].Etiquettes.Get("id_like") + " "
	switch {
	case systemesZypper.MatchString(sys):
		return "zypper"
	case systemesDnf.MatchString(sys):
		return "dnf"
	}
	return "apt"
}

// maxPaquetsAgent : plafond de l'agent (internal/agent/collect).
const maxPaquetsAgent = 200

// paquetsMachineL : le bloc, durée « Calcule » écrite dans la langue l
// (SPEC § 159 ; les phrases sont dans le gabarit).
func (c *Console) paquetsMachineL(ctx context.Context, m flotte.InfoMachine, t time.Time, l i18n.Langue) *vuePaquets {
	if c.lecteur == nil || !reValeurVariable.MatchString(m.Nom) {
		return nil
	}
	i := `{instance="` + m.Nom + `"}`
	une := func(expr string) (float64, bool) {
		ech, err := c.instant(ctx, expr, t)
		if err != nil || len(ech) == 0 || math.IsNaN(ech[0].Valeur) {
			return 0, false
		}
		return ech[0].Valeur, true
	}
	n, ok := une(`last_over_time(apt_upgrades_pending` + i + `[3h])`)
	r, _ := une(`last_over_time(node_reboot_required` + i + `[15m])`)
	redemarrage := r > 0
	if !ok || n <= 0 {
		// À jour (dit dans le bandeau), ou pas de gestionnaire de paquets
		// connu : bloc montré seulement si un redémarrage est attendu (le
		// cas habituel juste après la mise à jour).
		if !redemarrage {
			return nil
		}
		return &vuePaquets{Redemarrage: true, SansCompte: !ok}
	}
	v := &vuePaquets{Nombre: int(n), Redemarrage: redemarrage}
	if s, ok := une(`last_over_time(apt_upgrades_security_pending` + i + `[3h])`); ok {
		v.NbSecurite = int(s)
	}
	if ech, err := c.instant(ctx, `last_over_time(apt_upgrade_package`+i+`[10m])`, t); err == nil {
		// Agent mis à jour en 0.19 : la même ligne peut arriver deux fois
		// pendant 10 min (sans, puis avec l'étiquette « source ») ; on garde
		// celle qui a la source.
		vus := map[[3]string]int{}
		for _, e := range ech {
			l := lignePaquet{Nom: e.Etiquettes.Get("package"), Avant: e.Etiquettes.Get("from"),
				Apres: e.Etiquettes.Get("to"), Securite: e.Etiquettes.Get("security") == "1", Source: e.Etiquettes.Get("source")}
			k := [3]string{l.Nom, l.Avant, l.Apres}
			if j, ok := vus[k]; ok {
				if l.Source != "" {
					v.Lignes[j] = l
				}
				continue
			}
			vus[k] = len(v.Lignes)
			v.Lignes = append(v.Lignes, l)
		}
	}
	versions := make([]string, len(v.Lignes))
	for i, x := range v.Lignes {
		versions[i] = x.Apres
	}
	v.Outil = c.outilPaquets(ctx, m.Nom, versions, t)
	v.Lecture, v.Commande = lecturesPaquets[v.Outil], commandeMachine(v.Outil)
	// Sécurité d'abord, puis par nom.
	sort.Slice(v.Lignes, func(a, b int) bool {
		if v.Lignes[a].Securite != v.Lignes[b].Securite {
			return v.Lignes[a].Securite
		}
		return v.Lignes[a].Nom < v.Lignes[b].Nom
	})
	recus := len(v.Lignes)
	garder := v.Lignes[:0]
	for _, l := range v.Lignes {
		if l.Avant == "" {
			v.Nouveaux = append(v.Nouveaux, l)
		} else {
			garder = append(garder, l)
		}
	}
	v.Lignes = garder
	v.SansListe = recus == 0
	if v.NbSecurite > 0 && lireInterface(ctx, c.db).CVE {
		c.ajouterFailles(ctx, v, m.Nom, t)
	}
	if ech, err := c.instant(ctx, `last_over_time(mirador_agent_mises_a_jour_echec`+i+`[10m])`, t); err == nil && len(ech) > 0 {
		v.Echec = ech[0].Etiquettes.Get("raison")
	}
	if le, ok := une(`last_over_time(apt_upgrades_calcule_le` + i + `[3h])`); ok && le > 0 {
		v.AgentRecent = true
		if d := t.Sub(time.Unix(int64(le), 0)); d >= time.Minute {
			v.Calcule = i18n.Valeur(l, dureeLisible(d.Round(time.Minute)))
		}
	}
	v.Tronquee = recus >= maxPaquetsAgent && v.Nombre > len(v.Lignes)
	return v
}
