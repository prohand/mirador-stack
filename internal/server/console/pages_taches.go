// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/annonces"
	"mirador-stack/internal/server/auth"
	"mirador-stack/internal/server/nompbs"
	"mirador-stack/internal/server/taches"
	"mirador-stack/internal/server/web"
)

// Tâches planifiées (SPEC § 80) : page Infrastructure › Tâches planifiées, et
// adresse /ping/<jeton> appelée par une tâche à la fin de son exécution.

// --- /ping/<jeton>[/echec | /debut | /code/<n>]?duree=<s>&message=… ---------------
//
// Compatibilité (SPEC § 236) : les outils qui savent prévenir Healthchecks.io
// (borgmatic, resticprofile, autorestic, Duplicati…) ou Uptime Kuma (adresse
// « push ») appellent la même adresse :
//   - Healthchecks.io : /start, /fail, /log, /<code 0 à 255> ;
//   - Uptime Kuma : ?status=down (échec), ?msg=… ;
//   - taille et nombre de fichiers : ?octets= (ou bytes=), ?fichiers= (ou files=) ;
//   - durée : ?duree= (ou duration=), en secondes.

// limitePing : au plus 60 appels par minute et par adresse (une tâche en
// boucle ne remplit pas le journal).
type limitePing struct {
	mu     sync.Mutex
	minute int64
	nb     map[string]int
}

func (l *limitePing) permis(ip string, t time.Time) bool { return l.permisN(ip, t, 60) }

// permisN : au plus n appels par minute pour cette clé.
func (l *limitePing) permisN(ip string, t time.Time, n int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if m := t.Unix() / 60; m != l.minute || l.nb == nil {
		l.minute, l.nb = m, map[string]int{}
	}
	l.nb[ip]++
	return l.nb[ip] <= n
}

// cleLimite : clé de comptage d'une adresse pour limitePing. En IPv6, tout
// le /64 compte ensemble : une seule machine en a souvent un entier et
// changerait d'adresse à chaque appel pour passer la limite (SPEC § 181,
// revue du 10/12). IPv4 (y compris écrite en IPv6) : l'adresse seule.
func cleLimite(a netip.Addr) string {
	a = a.Unmap()
	if a.Is6() {
		if p, err := a.Prefix(64); err == nil {
			return p.String()
		}
	}
	return a.String()
}

// servirPing : appelé avant la liste d'adresses autorisées et sans
// session : le jeton (aléatoire, 144 bits, gardé haché) suffit, et il ne
// permet qu'une chose : noter « la tâche a tourné ».
func (c *Console) servirPing(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet && r.Method != http.MethodPost && r.Method != http.MethodHead {
		http.Error(w, "méthode refusée", http.StatusMethodNotAllowed)
		return
	}
	t := c.maintenant()
	ip := web.AdresseClient(r).String()
	if !c.pings.permis(cleLimite(web.AdresseClient(r)), t) {
		http.Error(w, "trop d'appels", http.StatusTooManyRequests)
		return
	}
	parts := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/ping/"), "/"), "/")
	jeton := parts[0]
	var sig taches.Signal
	lireCode := func(s string) bool {
		n, err := strconv.Atoi(s)
		if err != nil || n < 0 || n > 255 {
			http.Error(w, "code : 0 à 255", http.StatusBadRequest)
			return false
		}
		sig.Code = n
		return true
	}
	switch {
	case len(parts) == 1:
	case len(parts) == 2 && (parts[1] == "echec" || parts[1] == "fail"):
		sig.Code = 1
	case len(parts) == 2 && (parts[1] == "debut" || parts[1] == "start"):
		sig.Debut = true
	case len(parts) == 2 && parts[1] == "log":
		// Healthchecks.io : simple message, sans changer l'état de la tâche.
		// Le jeton est quand même vérifié (pas d'adresse « toujours OK »).
		if !taches.JetonConnu(r.Context(), c.db, jeton) {
			c.journal.Warn("ping de tâche : jeton inconnu", "ip", ip)
			http.Error(w, "jeton inconnu", http.StatusNotFound)
			return
		}
		_, _ = io.WriteString(w, "OK\n")
		return
	case len(parts) == 2 && parts[1] != "" && parts[1][0] >= '0' && parts[1][0] <= '9':
		if !lireCode(parts[1]) {
			return
		}
	case len(parts) == 3 && parts[1] == "code":
		if !lireCode(parts[2]) {
			return
		}
	default:
		http.Error(w, "adresse inconnue", http.StatusNotFound)
		return
	}
	qv := r.URL.Query()
	premier := func(noms ...string) string {
		for _, n := range noms {
			if v := qv.Get(n); v != "" {
				return v
			}
		}
		return ""
	}
	if s := premier("duree", "duration"); s != "" {
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil || n < 0 || n > 7*24*3600 {
			http.Error(w, "durée : nombre de secondes", http.StatusBadRequest)
			return
		}
		sig.Duree = time.Duration(n) * time.Second
	}
	// Taille (1 Po au plus) et nombre de fichiers (mille milliards au plus).
	if s := premier("octets", "bytes"); s != "" {
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil || n < 0 || n > 1<<50 {
			http.Error(w, "octets : nombre entier (0 à 1 Po)", http.StatusBadRequest)
			return
		}
		sig.Octets, sig.AvecOctets = float64(n), true
	}
	if s := premier("fichiers", "files"); s != "" {
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil || n < 0 || n > 1e12 {
			http.Error(w, "fichiers : nombre entier", http.StatusBadRequest)
			return
		}
		sig.Fichiers, sig.AvecFichiers = n, true
	}
	// Uptime Kuma : status=down = échec (status=up : réussie).
	if st := qv.Get("status"); st == "down" && sig.Code == 0 && !sig.Debut {
		sig.Code = 1
	}
	message := premier("message", "msg")
	if r.Method == http.MethodPost && message == "" {
		b, _ := io.ReadAll(io.LimitReader(r.Body, 200))
		message = strings.TrimSpace(string(b))
	}
	message = strings.Map(func(x rune) rune { // une ligne, sans caractère de contrôle
		if x < 32 || x == 127 {
			return ' '
		}
		return x
	}, message)
	sig.Message = message
	err := taches.Signaler(r.Context(), c.db, jeton, sig, t)
	switch {
	case errors.Is(err, taches.ErrJetonInconnu):
		c.journal.Warn("ping de tâche : jeton inconnu", "ip", ip)
		http.Error(w, "jeton inconnu", http.StatusNotFound)
	case err != nil:
		http.Error(w, "base indisponible", http.StatusServiceUnavailable)
	default:
		c.opt.Annonces.Dire(annonces.Taches, "") // pages ouvertes (SPEC § 527)
		_, _ = io.WriteString(w, "OK\n")
	}
}

// --- Page ---------------------------------------------------------------------------

type ligneTache struct {
	T        taches.Tache
	Etat     taches.Etat
	Attendue string // « chaque jour, marge 1 h », « selon le timer, marge 1 h »
	Source   string // « Timer systemd », « Conteneur Docker »…
	Fin      time.Time
	Duree    string
	Message  string
	Classe   string // trait de la ligne : ok, echec
	// Description : ce que fait la tâche, en clair (« Sauvegarde des VM et
	// conteneurs… », retour du 20/11 : « à quoi correspond cette tâche ? »).
	Description string
	Puces       []puceTache // infos courtes (sauvegardes Proxmox, SPEC § 89)
	// Prochaine exécution (retour du 20/11) : annoncée par le timer ou le
	// planning Proxmox, sinon estimée (dernière fin + fréquence).
	Prochaine        time.Time
	ProchaineTexte   string // « dans 9 h », « prévue il y a 2 h »
	ProchaineEstimee bool
	// Historique (SPEC § 95) : frise des dernières exécutions, durée habituelle.
	Frise      []caseFriseTache
	Habituelle string
}

type tacheDetectee struct {
	taches.Detectee
	SourceTexte    string
	Fin            time.Time
	Code           int
	Systeme        bool // tâche du système (apt, logrotate…) : rangée à part
	Description    string
	Puces          []puceTache
	Prochaine      time.Time
	ProchaineTexte string
	Frise          []caseFriseTache
}

// prochaineTache : prochaine exécution annoncée (timer systemd, planning
// Proxmox) ; sinon estimée d'après la dernière fin et la fréquence attendue.
func prochaineTache(r taches.Releve, periode time.Duration) (time.Time, bool) {
	if !r.Prochaine.IsZero() {
		return r.Prochaine, false
	}
	if periode > 0 && !r.Fin.IsZero() {
		return taches.Attendue(r.Fin, periode), true
	}
	return time.Time{}, false
}

// prochaineTexteL : « dans 9 h », « prévue il y a 2 h » ("" : inconnue).
func prochaineTexteL(l i18n.Langue, p, maintenant time.Time) string {
	switch {
	case p.IsZero():
		return ""
	case !p.Before(maintenant):
		return i18n.Valeur(l, "dans "+dureeLisible(p.Sub(maintenant)))
	}
	return i18n.Tf(l, "prévue il y a %s", i18n.Valeur(l, dureeLisible(maintenant.Sub(p))))
}

// puceTache : info courte affichée sous une tâche.
type puceTache struct{ Texte, Classe string }

// pucesTacheL : infos de la dernière sauvegarde Proxmox (SPEC § 89), dans
// une langue.
func pucesTacheL(l i18n.Langue, r taches.Releve) []puceTache {
	var out []puceTache
	if n := len(r.VMs); n > 0 {
		out = append(out, puceTache{strconv.Itoa(n) + " VM/CT", ""})
		var echecs []string
		var octets float64
		for _, v := range r.VMs {
			if !v.OK {
				echecs = append(echecs, v.ID)
			}
			octets += v.Ecrit()
		}
		if len(echecs) > 0 {
			t := i18n.Tf(l, "%d en échec : %s", len(echecs), strings.Join(echecs[:min(len(echecs), 4)], ", "))
			if len(echecs) > 4 {
				t += "…"
			}
			out = append(out, puceTache{t, "er"})
		}
		if octets > 0 {
			out = append(out, puceTache{i18n.Valeur(l, tailleLisible(int64(octets))), ""})
		}
	}
	for _, x := range r.Resume { // tâches Proxmox Backup Server (SPEC § 95)
		cl := ""
		if strings.HasPrefix(x.Nom, "Erreurs") && x.Valeur != "0" {
			cl = "er"
		}
		// Noms écrits par l'agent (« Place libérée »…) : traduits s'ils sont au catalogue.
		out = append(out, puceTache{i18n.T(l, x.Nom) + deuxPointsOutils(l) + valeurPBS(l, x.Valeur), cl})
	}
	if r.Stockage != "" {
		out = append(out, puceTache{i18n.T(l, "vers") + " " + r.Stockage, ""})
	}
	if r.Planning != "" {
		out = append(out, puceTache{i18n.Tf(l, "planning Proxmox : %s", r.Planning), ""})
	}
	if r.Commentaire != "" {
		out = append(out, puceTache{entreGuillemets(l, r.Commentaire), ""})
	}
	return out
}

type donneesTaches struct {
	Suivies              []ligneTache
	NbOK, NbProbleme     int
	Detectees, DuSysteme []tacheDetectee
	Machines             []string
	Nouveau              *nouveauPing // jeton tout juste créé (montré une fois)
	// NbDetecteesEchec : tâches détectées, pas suivies, dont la dernière
	// exécution a échoué (comptées dans « À regarder », SPEC § 266).
	NbDetecteesEchec int
	Base             string // https://hôte
	// Groupes : tâches suivies par machine (SPEC § 95) ; Probleme : filtre
	// « en problème seulement ».
	Groupes  []groupeTaches
	Probleme bool
	// Coupee… : listes trop longues pour être envoyées entières (SPEC § 625).
	CoupeeSuivies, CoupeeDetectees, CoupeeSysteme listeCoupee
	// Montrees… : lignes envoyées ; Detectees et DuSysteme restent entières
	// pour les comptes.
	MontreesDetectees, MontreesSysteme []tacheDetectee
	// Q : recherche par nom de tâche ou de machine (grand parc, SPEC § 141).
	Q string
	// NbSauvegardes, NbSauvProbleme : sauvegardes suivies, montrées dans
	// la page Sauvegardes seulement (sortirSauvegardes, SPEC § 452).
	NbSauvegardes, NbSauvProbleme int
	// SansSauvegarde : VM et conteneurs qu'aucun travail de sauvegarde
	// Proxmox ne couvre (SPEC § 95, lu par l'assistant root).
	SansSauvegarde []vmSansSauvegarde
	// Exclus : invités que l'utilisateur a retirés de la surveillance
	// (« Ne pas surveiller », retour du 25/11).
	Exclus []alertes.InviteExclu
	// Gardés pour la page Sauvegardes (SPEC § 236) : historique et tâches
	// détectées, déjà lus ici (pas de seconde lecture).
	hist map[string][]taches.Execution
	det  map[string]*taches.Detectee
	// relevesIllisibles : lecture des relevés en échec (det est vide).
	relevesIllisibles bool
}

type vmSansSauvegarde struct{ Machine, ID, Type, Nom string }

type nouveauPing struct{ Nom, URL string }

var textesSources = map[string]string{"systemd": "Timer systemd", "docker": "Conteneur Docker", "pve": "Sauvegarde Proxmox VE",
	"pbs": "Proxmox Backup Server", taches.SourcePing: "Signal (curl)", taches.SourceWindows: "Journal Windows",
	taches.SourceVeeam: "Veeam Backup & Replication", taches.SourceCommvault: "Commvault",
	taches.SourceHyperBackup: "Hyper Backup", taches.SourceActiveBackup: "Active Backup for Business"}

// descriptionTacheL : ce que fait une tâche, en clair, d'après sa source et son
// nom (tâches Proxmox : « type [identifiant] », lues dans le journal des
// tâches du nœud, SPEC § 80).
func descriptionTacheL(l i18n.Langue, source, nom string) string {
	typ, id, _ := strings.Cut(nom, " ")
	switch source {
	case "pve":
		if typ == "vzdump" {
			if id == "" {
				return i18n.T(l, "Sauvegarde planifiée des VM et conteneurs (travail de Datacenter › Sauvegarde, lancé sur ce nœud)")
			}
			return i18n.Tf(l, "Sauvegarde de la VM ou du conteneur %s", id)
		}
	case "pbs":
		quoi := map[string]string{
			"backup": "Sauvegarde reçue par Proxmox Backup Server", "garbage_collection": "Nettoyage du datastore (garbage collection)",
			"verify": "Vérification des sauvegardes", "verificationjob": "Vérification planifiée des sauvegardes",
			"prune": "Élagage des anciennes sauvegardes", "prunejob": "Élagage planifié des anciennes sauvegardes",
			"syncjob": "Synchronisation avec un autre Proxmox Backup Server",
		}[typ]
		if typ == "syncjob" { // SPEC § 421
			if s, ok := nompbs.LireSynchro(id); ok && s.Local() {
				return i18n.Tf(l, "Copie entre deux datastores de ce Proxmox Backup Server (travail %s)", s.Travail)
			} else if ok {
				return i18n.T(l, quoi) + " (" + s.Distant + i18n.Tf(l, ", travail %s", s.Travail) + ")"
			}
		}
		quoi = i18n.T(l, quoi)
		if quoi != "" && id != "" {
			_, id, _ = strings.Cut(nompbs.Tache(nom), " ")
			return quoi + " (" + id + ")"
		}
		return quoi
	case "docker":
		return i18n.T(l, "Conteneur lancé pour une tâche, puis arrêté (code de sortie suivi)")
	case "systemd":
		return i18n.Tf(l, "Timer systemd : lance le service %s automatiquement", strings.TrimSuffix(nom, ".timer"))
	case taches.SourceWindows: // SPEC § 236
		return i18n.T(l, "Sauvegarde lue dans le journal d'événements Windows (début, fin, résultat)")
	case taches.SourceVeeam, taches.SourceCommvault: // SPEC § 257
		return i18n.T(l, "Travail de sauvegarde lu par le collecteur dans l'API du serveur de sauvegarde (dernier résultat, heures, message)")
	case taches.SourceHyperBackup, taches.SourceActiveBackup: // SPEC § 628
		return i18n.T(l, "Sauvegarde d'un NAS Synology, lue par le collecteur dans DSM (dernier résultat, heures)")
	}
	return ""
}

// messageTacheL : message d'une tâche dans la langue de la page. Ceux d'un
// NAS Synology sont écrits par le collecteur (SPEC § 628) ; les autres sont
// donnés par l'outil, tels quels.
func messageTacheL(l i18n.Langue, source, message string) string {
	if source == taches.SourceHyperBackup || source == taches.SourceActiveBackup {
		return i18n.T(l, message)
	}
	return message
}

// timerSysteme : timers livrés avec le système (rangés à part, rarement utiles).
func timerSysteme(nom string) bool {
	for _, p := range []string{"apt-daily", "man-db", "fstrim", "logrotate", "e2scrub", "dpkg-db-backup", "motd-news", "systemd-",
		"plocate", "mlocate", "sysstat", "phpsessionclean", "ua-timer", "update-notifier", "fwupd", "pve-daily-update", "proxmox-backup-daily-update",
		"anacron", "snapd", "apt-listbugs", "exim4-base", "certbot-renew-hook"} {
		if strings.HasPrefix(nom, p) {
			return true
		}
	}
	return false
}

func periodeTexte(d time.Duration) string {
	switch d {
	case 0:
		return "selon le timer"
	case time.Hour:
		return "chaque heure"
	case 24 * time.Hour:
		return "chaque jour"
	case 7 * 24 * time.Hour:
		return "chaque semaine"
	}
	return "toutes les " + dureeLisible(d)
}

// attendueTache : « chaque jour, marge 1 h » dans une langue.
func attendueTache(l i18n.Langue, t taches.Tache) string {
	marge := i18n.Valeur(l, dureeLisible(t.Marge))
	if t.Periode == 0 && t.Source == "pve" {
		s := i18n.Tf(l, "selon le planning Proxmox, marge %s", marge)
		if t.Releve.Prochaine.IsZero() {
			s += i18n.T(l, " (planning non lu : retard non surveillé)")
		}
		return s
	}
	per := periodeTexte(t.Periode)
	if l != i18n.FR {
		per = i18n.Message(l, per) // « toutes les 2 h » : modèle « toutes les %s »
	}
	return i18n.Tf(l, "%s, marge %s", per, marge)
}

// deuxPointsOutils : « : » en français ; en anglais, pas d'espace avant.
func deuxPointsOutils(l i18n.Langue) string {
	if l == i18n.EN {
		return ": "
	}
	return " : "
}

// etatTache : état calculé par le paquet taches, textes traduits.
func etatTache(l i18n.Langue, e taches.Etat) taches.Etat {
	if l == i18n.FR {
		return e
	}
	e.Texte = i18n.Message(l, e.Texte)
	if len(e.Anomalies) > 0 {
		a := make([]taches.Anomalie, len(e.Anomalies))
		for i, x := range e.Anomalies {
			x.Court, x.Texte = i18n.Message(l, x.Court), i18n.Message(l, x.Texte)
			a[i] = x
		}
		e.Anomalies = a
	}
	return e
}

// texteRelevesIllisibles : message des pages et du rapport de la semaine.
const texteRelevesIllisibles = "Relevés des tâches illisibles en ce moment : dernières exécutions enregistrées seulement ; tâches détectées et couverture des sauvegardes incomplètes."

// relevesTaches : dernières exécutions envoyées par les agents (tout le
// parc, ou une seule machine). Lecture en échec (faux) : dit sur la page, jamais pris pour « aucune
// tâche » ; les tâches suivies montrent leur dernière exécution enregistrée.
func (c *Console) relevesTaches(q *req, machine string) (map[string]*taches.Detectee, bool) {
	ctx := q.r.Context()
	lire := taches.Lire(func(expr string) ([]alertes.Echantillon, error) { return c.instantParc(ctx, expr, q.t) })
	if machine != "" {
		lire = lire.DeMachine(machine)
	}
	det, err := taches.Detectees(lire)
	if err == nil {
		return det, true
	}
	if ctx.Err() == nil { // sinon page quittée : personne à prévenir
		c.journal.Warn("relevés des tâches illisibles", "err", err)
		c.sessions.Modifier(q.s.Empreinte, func(s *auth.Session) {
			if s.Alerte == "" { // garder le refus d'un formulaire
				s.Alerte = texteRetour(q, texteRelevesIllisibles)
			}
		})
	}
	return nil, false
}

// donneesTaches : tâches suivies et détectées ; machine non vide : seulement
// celles de cette machine (page de la machine).
func (c *Console) donneesTaches(q *req, machine string) donneesTaches {
	ctx := q.r.Context()
	d := donneesTaches{Base: "https://" + q.r.Host}
	det, lus := c.relevesTaches(q, machine)
	d.relevesIllisibles = !lus
	ts, err := taches.Lister(ctx, c.db)
	if err != nil {
		c.flash(q, "", err.Error())
	}
	// Fiche d'une machine : ses tâches seulement (SPEC § 625), sinon tout
	// l'historique du parc était relu pour quelques lignes.
	if machine != "" {
		ts = slices.DeleteFunc(ts, func(t taches.Tache) bool { return t.Machine != machine })
	}
	ts, _ = taches.AvecDernieres(ctx, c.db, taches.AvecReleves(ts, det))
	// Historique (SPEC § 95) : 30 dernières exécutions de chaque tâche.
	cles := make([]string, 0, len(ts)+len(det))
	suivies := map[string]bool{}
	for _, t := range ts {
		suivies[t.Cle] = true
		cles = append(cles, t.Cle)
	}
	for k := range det {
		if !suivies[k] {
			cles = append(cles, k)
		}
	}
	hist, _ := taches.Historiques(ctx, c.db, cles, 30)
	d.hist, d.det = hist, det
	for _, t := range ts {
		h := hist[t.Cle]
		l := ligneTache{T: t, Etat: etatTache(q.l, taches.AvecAnomalies(taches.Calculer(t, t.Releve, q.t), taches.Anomalies(t.Releve, h, q.t))),
			Source: q.T(textesSources[t.Source]), Fin: t.Releve.Fin, Message: messageTacheL(q.l, t.Source, t.Releve.Message),
			Description: descriptionTacheL(q.l, t.Source, t.Nom), Puces: pucesTacheL(q.l, t.Releve), Frise: friseTacheL(q.l, h)}
		if d := taches.DureeHabituelle(h, time.Time{}); d > 0 {
			l.Habituelle = q.V(dureeLisible(d))
		}
		l.Prochaine, l.ProchaineEstimee = prochaineTache(t.Releve, t.Periode)
		l.ProchaineTexte = prochaineTexteL(q.l, l.Prochaine, q.t)
		l.Attendue = attendueTache(q.l, t)
		if !t.Releve.Debut.IsZero() && !t.Releve.Fin.IsZero() && !t.Releve.Fin.Before(t.Releve.Debut) {
			l.Duree = q.V(dureeLisible(t.Releve.Fin.Sub(t.Releve.Debut)))
			if t.Releve.Fin.Sub(t.Releve.Debut) < time.Minute {
				l.Duree = strconv.Itoa(int(t.Releve.Fin.Sub(t.Releve.Debut)/time.Second)) + " s"
			}
		}
		switch {
		case l.Etat.Probleme:
			l.Classe = "echec"
			d.NbProbleme++
		case l.Etat.Classe == "ok":
			l.Classe = "ok"
			d.NbOK++
		}
		d.Suivies = append(d.Suivies, l)
	}
	for k, x := range det {
		if suivies[k] || x.Source == taches.SourcePing {
			continue
		}
		td := tacheDetectee{Detectee: *x, SourceTexte: q.T(textesSources[x.Source]), Fin: x.Releve.Fin, Code: x.Releve.Code,
			Systeme: x.Source == "systemd" && timerSysteme(x.Nom), Description: descriptionTacheL(q.l, x.Source, x.Nom), Puces: pucesTacheL(q.l, x.Releve),
			Prochaine: x.Releve.Prochaine, ProchaineTexte: prochaineTexteL(q.l, x.Releve.Prochaine, q.t), Frise: friseTacheL(q.l, hist[k])}
		if td.Systeme {
			d.DuSysteme = append(d.DuSysteme, td)
		} else {
			if td.Code != 0 {
				d.NbDetecteesEchec++
			}
			d.Detectees = append(d.Detectees, td)
		}
	}
	for _, l := range [][]tacheDetectee{d.Detectees, d.DuSysteme} {
		sort.Slice(l, func(i, j int) bool {
			// Échecs d'abord (SPEC § 266) : ce qui demande d'agir en tête.
			if (l[i].Code != 0) != (l[j].Code != 0) {
				return l[i].Code != 0
			}
			if l[i].Machine != l[j].Machine {
				return l[i].Machine < l[j].Machine
			}
			return l[i].Nom < l[j].Nom
		})
	}
	exclus := map[string]bool{}
	if l, err := alertes.LireInvitesExclus(ctx, c.db); err == nil {
		for _, x := range l {
			if machine == "" || x.Machine == machine {
				d.Exclus = append(d.Exclus, x)
			}
			exclus[x.Machine+"/"+x.ID] = true
		}
	}
	if ech, err := c.instantParc(ctx, `mirador_pve_invite_sans_sauvegarde == 1`, q.t); err == nil {
		for _, e := range ech {
			v := vmSansSauvegarde{Machine: e.Etiquettes.Get("instance"), ID: e.Etiquettes.Get("id"), Type: e.Etiquettes.Get("type"), Nom: e.Etiquettes.Get("nom")}
			if exclus[v.Machine+"/"+v.ID] {
				continue
			}
			if machine == "" || v.Machine == machine {
				d.SansSauvegarde = append(d.SansSauvegarde, v)
			}
		}
		sort.Slice(d.SansSauvegarde, func(i, j int) bool {
			a, b := d.SansSauvegarde[i], d.SansSauvegarde[j]
			if a.Machine != b.Machine {
				return a.Machine < b.Machine
			}
			return a.ID < b.ID
		})
	}
	if machine != "" {
		return d
	}
	if rows, err := c.db.QueryContext(ctx, `SELECT nom FROM machines WHERE statut = 'approuvee' ORDER BY nom`); err == nil {
		for rows.Next() {
			var n string
			if rows.Scan(&n) == nil {
				d.Machines = append(d.Machines, n)
			}
		}
		c.lectureIncomplete(rows.Err(), "donneesTaches")
		_ = rows.Close()
	}
	return d
}

// tachesMachine : bloc de la page d'une machine (nil : aucune tâche).
func (c *Console) tachesMachine(q *req, machine string) *donneesTaches {
	d := c.donneesTaches(q, machine)
	if len(d.Suivies) == 0 && len(d.Detectees) == 0 {
		return nil
	}
	return &d
}

// nbTachesEnProbleme : compteur du menu (tâches suivies en échec ou en
// retard, d'après les séries écrites chaque minute par le serveur). Les
// sauvegardes ont leur propre compteur (nbSauvegardesEnProbleme), sauf module
// Sauvegardes décoché (SPEC § 452).
func (c *Console) nbTachesEnProbleme(ctx context.Context, t time.Time) int {
	if c.lecteur == nil {
		return 0
	}
	sauf := ""
	if c.sauvegardesActif() {
		sauf = " unless on (instance, source, tache) mirador_tache_sauvegarde"
	}
	ech, err := c.instant(ctx, `count(((mirador_tache_echeance_timestamp_seconds < time())
		or on (instance, source, tache) (mirador_tache_suivie and on (instance, source, tache) mirador_tache_code != 0)
		or on (instance, source, tache) max by (instance, source, tache) (mirador_tache_anomalie))`+sauf+`) or vector(0)`, t)
	if err != nil || len(ech) == 0 || math.IsNaN(ech[0].Valeur) {
		return 0
	}
	return int(ech[0].Valeur)
}

func (c *Console) pageTaches(q *req) {
	// « + Ajouter une tâche » : page à part, comme « Ajouter une machine »
	// et « Ajouter une sonde » (SPEC § 266).
	if v := q.r.URL.Query(); q.admin() && (v.Get("ajout") != "" || v.Get("quoi") != "") {
		c.pageAjoutTache(q, v.Get("quoi"), nil, nil)
		return
	}
	d := c.donneesTaches(q, "")
	c.sortirSauvegardes(q.r.Context(), &d)
	d.Probleme = q.r.URL.Query().Get("filtre") == "probleme"
	c.rendreTaches(q, d)
}

// sortirSauvegardes : une sauvegarde est montrée à un seul endroit, la page
// Sauvegardes (SPEC § 452). Module Sauvegardes décoché : elle reste ici.
func (c *Console) sortirSauvegardes(ctx context.Context, d *donneesTaches) {
	if !c.sauvegardesActif() {
		return
	}
	mots := taches.LireMots(ctx, c.db)
	var suivies []ligneTache
	for _, l := range d.Suivies {
		if !taches.EstSauvegarde(l.T, mots) {
			suivies = append(suivies, l)
			continue
		}
		d.NbSauvegardes++
		switch {
		case l.Etat.Probleme:
			d.NbSauvProbleme++
			d.NbProbleme--
		case l.Etat.Classe == "ok":
			d.NbOK--
		}
	}
	d.Suivies = suivies
	// Détectées : la page Sauvegardes les propose déjà.
	var detectees []tacheDetectee
	for _, x := range d.Detectees {
		if _, ok := taches.Reconnue(x.Source, x.Nom, mots); !ok {
			detectees = append(detectees, x)
		} else if x.Code != 0 {
			d.NbDetecteesEchec--
		}
	}
	d.Detectees = detectees
}

// pageDeLaTache : page qui montre une tâche suivie (retour d'un formulaire).
func (c *Console) pageDeLaTache(ctx context.Context, t *taches.Tache) string {
	if t != nil && c.sauvegardesActif() && taches.EstSauvegarde(*t, taches.LireMots(ctx, c.db)) {
		return "/backups"
	}
	return "/tasks"
}

// rendreTaches : page des tâches (groupes par machine, filtre).
func (c *Console) rendreTaches(q *req, d donneesTaches) {
	d.Q = strings.TrimSpace(q.r.URL.Query().Get("q"))
	if len(d.Q) > 100 {
		d.Q = couperUTF8(d.Q, 100)
	}
	suivies := d.Suivies
	if d.Q != "" {
		qmin := strings.ToLower(d.Q)
		suivies = nil
		for _, l := range d.Suivies {
			if strings.Contains(strings.ToLower(l.T.Nom+" "+l.T.Affiche()+" "+l.T.Machine), qmin) {
				suivies = append(suivies, l)
			}
		}
		d.Detectees = chercherDetectees(d.Detectees, qmin)
		d.DuSysteme = chercherDetectees(d.DuSysteme, qmin)
	}
	d.Groupes = grouperTaches(suivies, d.Probleme)
	if d.Probleme {
		d.Detectees = filtrerEchecs(d.Detectees)
		d.DuSysteme = filtrerEchecs(d.DuSysteme)
	}
	d.Groupes, d.CoupeeSuivies = couperGroupesTaches(q, d.Groupes)
	d.couperDetectees(q)
	c.rendre(q, "taches", "Tâches planifiées", "taches", d)
}

// couperDetectees : tâches détectées envoyées par la page (SPEC § 625).
func (d *donneesTaches) couperDetectees(q *req) {
	enEchec := func(x tacheDetectee) bool { return x.Code != 0 }
	d.MontreesDetectees, d.CoupeeDetectees = couperListe(q, d.Detectees, enEchec)
	d.MontreesSysteme, d.CoupeeSysteme = couperListe(q, d.DuSysteme, enEchec)
}

// chercherDetectees : tâches détectées dont le nom ou la machine contient qmin.
func chercherDetectees(l []tacheDetectee, qmin string) []tacheDetectee {
	var out []tacheDetectee
	for _, x := range l {
		if strings.Contains(strings.ToLower(x.Nom+" "+x.Affiche()+" "+x.Machine), qmin) {
			out = append(out, x)
		}
	}
	return out
}

// filtrerEchecs : tâches détectées dont la dernière exécution a échoué.
func filtrerEchecs(l []tacheDetectee) []tacheDetectee {
	var out []tacheDetectee
	for _, x := range l {
		if x.Code != 0 {
			out = append(out, x)
		}
	}
	return out
}

// lireReglagesTache : fréquence, marge, gravité du formulaire.
func lireReglagesTache(f url.Values) (taches.Tache, error) {
	var t taches.Tache
	t.Nom = strings.TrimSpace(f.Get("nom"))
	t.Libelle = strings.TrimSpace(f.Get("libelle"))
	t.Gravite = f.Get("gravite")
	if t.Gravite == "" {
		t.Gravite = "warning"
	}
	per := f.Get("periode")
	switch per {
	case "", "0":
	case "autre":
		n, err := strconv.Atoi(strings.TrimSpace(f.Get("minutes")))
		if err != nil || n < 1 {
			return t, errors.New("fréquence : nombre de minutes")
		}
		t.Periode = time.Duration(n) * time.Minute
	default:
		n, err := strconv.Atoi(per)
		if err != nil {
			return t, errors.New("fréquence inconnue")
		}
		t.Periode = time.Duration(n) * time.Second
	}
	h, err := strconv.ParseFloat(strings.ReplaceAll(strings.TrimSpace(f.Get("marge")), ",", "."), 64)
	if err != nil || !(h >= 0 && h <= 168) { // « NaN » compris
		return t, errors.New("marge : nombre d'heures (0 à 168)")
	}
	t.Marge = time.Duration(h * float64(time.Hour))
	// « C'est une sauvegarde » (SPEC § 236) : 0 automatique, 1 oui, -1 non.
	switch f.Get("sauvegarde") {
	case "", "0":
	case "1":
		t.Sauvegarde = 1
	case "-1":
		t.Sauvegarde = -1
	default:
		return t, errors.New("sauvegarde : automatique, oui ou non")
	}
	return t, nil
}

// postTaches : actions de la page Tâches. Revue du 28/11 : créer une
// adresse de signal, en refaire une, ne plus suivre une tâche ou une VM
// (une alerte de moins) demandent le code 2FA, ou le mode administration
// (docs/interface-web.md § 3).
func (c *Console) postTaches(q *req) {
	ctx := q.r.Context()
	f := q.r.PostForm
	id, _ := strconv.ParseInt(f.Get("id"), 10, 64)
	var err error
	msg, page := "", "/tasks"
	switch f.Get("action") {
	case "suivre":
		var t taches.Tache
		if t, err = lireReglagesTache(f); err == nil {
			t.Source, t.Machine = f.Get("source"), f.Get("machine")
			if err = taches.Suivre(ctx, c.db, t, q.t); err == nil {
				msg, page = "tâche « "+t.Nom+" » suivie", c.pageDeLaTache(ctx, &t)
				_ = Auditer(ctx, c.db, q.qui(), "tache_suivie", t.Machine+" "+t.Nom, "", "", q.ip.String(), q.t)
			}
		}
	case "creer":
		// Page « Ajouter une tâche » (SPEC § 266) : refusée, la saisie
		// revient remplie avec le message ; créée, l'étape 3 montre
		// l'adresse à coller.
		t, e := lireReglagesTache(f)
		t.Machine = f.Get("machine")
		if e == nil {
			e = c.verifierCode(q)
		}
		var jeton string
		if e == nil {
			jeton, e = taches.CreerPing(ctx, c.db, t, q.t)
		}
		if e != nil {
			c.flash(q, "", e.Error())
			c.pageAjoutTache(q, "curl", &t, nil)
			return
		}
		_ = Auditer(ctx, c.db, q.qui(), "tache_creee", t.Nom, "", "", q.ip.String(), q.t)
		c.pageAjoutTache(q, "curl", nil, &nouveauPing{Nom: t.Nom, URL: "https://" + q.r.Host + "/ping/" + jeton})
		return
	case "jeton":
		if err = c.verifierCode(q); err != nil {
			break
		}
		var jeton string
		if jeton, err = taches.NouveauJeton(ctx, c.db, id); err == nil {
			_ = Auditer(ctx, c.db, q.qui(), "tache_jeton", strconv.FormatInt(id, 10), "", "", q.ip.String(), q.t)
			d := c.donneesTaches(q, "")
			c.sortirSauvegardes(ctx, &d)
			d.Nouveau = &nouveauPing{Nom: f.Get("nom"), URL: d.Base + "/ping/" + jeton}
			c.rendreTaches(q, d)
			return
		}
	case "modifier":
		var t taches.Tache
		if t, err = lireReglagesTache(f); err == nil {
			avant := c.tacheParID(ctx, id)
			t.ID, t.Source = id, f.Get("source")
			if avant != nil {
				t.Source = avant.Source // celle de la base, pas du formulaire
			}
			// Un délai plus long ferait taire l'alerte de retard (SPEC § 315).
			if err = c.verifierCode(q); err != nil {
				break
			}
			if err = taches.Modifier(ctx, c.db, t); err == nil {
				msg = "tâche modifiée"
				apres := c.tacheParID(ctx, id)
				page = c.pageDeLaTache(ctx, apres)
				if apres != nil && avant != nil && resumeTache(avant) != resumeTache(apres) {
					_ = Auditer(ctx, c.db, q.qui(), "tache_modifiee", strings.TrimSpace(apres.Machine+" "+apres.Nom), resumeTache(avant), resumeTache(apres), q.ip.String(), q.t)
				}
			}
		}
	case "retirer":
		if err = c.verifierCode(q); err != nil {
			break
		}
		if err = taches.Retirer(ctx, c.db, id); err == nil {
			msg = "tâche retirée"
			_ = Auditer(ctx, c.db, q.qui(), "tache_retiree", f.Get("nom"), "", "", q.ip.String(), q.t)
		}
	case "exclure_vm":
		if err = c.verifierCode(q); err != nil {
			break
		}
		// « Ne pas surveiller » (retour du 25/11) : cet invité de ce nœud
		// sort de la règle VMSansSauvegarde (audit dans ExclureInvite).
		e := alertes.InviteExclu{Machine: f.Get("machine"), ID: f.Get("vm"), Nom: f.Get("nom"), Motif: f.Get("motif"), Qui: q.qui()}
		if err = alertes.ExclureInvite(ctx, c.db, e, q.t); err == nil {
			msg = "VM " + e.ID + " de " + e.Machine + " plus surveillée : l'alerte se fermera seule d'ici quelques minutes"
		}
	case "reintegrer_vm":
		if err = alertes.ReintegrerInvite(ctx, c.db, f.Get("machine"), f.Get("vm"), q.qui(), q.t); err == nil {
			msg = "VM " + f.Get("vm") + " de " + f.Get("machine") + " de nouveau surveillée"
		}
	default:
		err = errors.New("action inconnue")
	}
	if r := f.Get("retour"); retourVerifierSur(r) && (f.Get("action") == "exclure_vm" || f.Get("action") == "reintegrer_vm") {
		c.retour(q, r, err, msg)
		return
	}
	// Formulaires de la page Sauvegardes (SPEC § 236) : retour sur elle.
	if r := f.Get("retour"); retourSauvegardes(r) && f.Get("action") != "creer" && f.Get("action") != "jeton" {
		c.retour(q, r, err, msg)
		return
	}
	c.retour(q, page, err, msg)
}

// tacheParID : tâche suivie, nil si absente.
func (c *Console) tacheParID(ctx context.Context, id int64) *taches.Tache {
	ts, err := taches.Lister(ctx, c.db)
	if err != nil {
		return nil
	}
	for i := range ts {
		if ts[i].ID == id {
			return &ts[i]
		}
	}
	return nil
}

// resumeTache : réglages d'une tâche pour le journal d'audit (avant, après).
func resumeTache(t *taches.Tache) string {
	return fmt.Sprintf("nom=%s affiché=%s période=%s marge=%s gravité=%s sauvegarde=%d", // i18n:non
		t.Nom, t.Libelle, t.Periode, t.Marge, t.Gravite, t.Sauvegarde)
}
