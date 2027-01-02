// SPDX-License-Identifier: GPL-3.0-or-later

// Package changements repère ce qui change sur les machines (SPEC § 47,
// idée reprise de New Relic « change tracking », idée seulement) :
// paquets mis à jour, redémarrage, noyau, version de l'agent, conteneur
// redémarré ou recréé. Tout vient des métriques déjà envoyées ; le
// serveur compare chaque minute avec la dernière valeur vue (gardée en base)
// et écrit un changement quand elle bouge.
package changements

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/heuresure"
)

// Types de changement.
const (
	Paquets     = "paquets"
	Redemarrage = "redemarrage"
	Noyau       = "noyau"
	Agent       = "agent"
	Conteneur   = "conteneur"
	Port        = "port" // port ouvert ou fermé (demande du 27/11)
	// SPEC § 345 et 346 : lus dans les logs (cyber), et empreintes de
	// fichiers envoyées par l'agent.
	Compte  = "compte"  // compte créé ou supprimé, mot de passe changé
	Droits  = "droits"  // droits d'administration donnés
	Fichier = "fichier" // fichier sensible modifié
	Tache   = "tache"   // tâche cron, service systemd… (SPEC § 366)
	Suid    = "suid"    // nouveau fichier qui donne les droits root (SPEC § 512)
)

// Cyber : les types montrés sur la page Cybersécurité.
var Cyber = []string{Compte, Droits, Fichier, Tache, Suid}

// Conservation : 90 jours.
const Conservation = 90 * 24 * time.Hour

// Changement : une ligne de la table changements.
type Changement struct {
	ID      int64
	Machine string
	Le      time.Time
	Type    string
	Detail  string
}

// Lecteur : requêtes instantanées sur les métriques.
type Lecteur interface {
	Instant(ctx context.Context, expr string, t time.Time) ([]alertes.Echantillon, error)
}

// Detecteur : comparaison chaque minute.
type Detecteur struct {
	DB      *sql.DB
	Lecteur Lecteur
	Journal *slog.Logger

	etat     map[string]string // cle → valeur (copie de changements_etat)
	charge   bool
	purgeeLe time.Time
	// relire : une machine a été supprimée (sa part de changements_etat
	// est effacée en base) ; l'état en mémoire est relu au prochain tour.
	// Sinon une nouvelle machine du même nom héritait de l'ancien état
	// (paquets « ajoutés » en masse). Revue du 16/12, SPEC § 230.2.
	relire atomic.Bool

	mu      sync.Mutex
	attente []Changement // voir Signaler
}

// maxAttente : changements signalés gardés entre deux tours.
const maxAttente = 1000

// Signaler : un changement vu ailleurs que dans les métriques (comptes et
// droits, lus dans les logs). Écrit au tour suivant, avec les mêmes plafonds ;
// le même changement répété n'est écrit qu'une fois par tour.
func (d *Detecteur) Signaler(c Changement) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, x := range d.attente {
		if x.Machine == c.Machine && x.Type == c.Type && x.Detail == c.Detail {
			return
		}
	}
	if len(d.attente) < maxAttente && c.Machine != "" {
		d.attente = append(d.attente, c)
	}
}

// Relire : l'état sera relu de la base au prochain tour (appelé après la
// suppression d'une machine ; sans verrou, le tour garde la main).
func (d *Detecteur) Relire() { d.relire.Store(true) }

// Boucle : un tour par minute jusqu'à l'arrêt.
func (d *Detecteur) Boucle(ctx context.Context) {
	if d.Journal == nil {
		d.Journal = slog.New(slog.DiscardHandler)
	}
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := d.Tour(ctx, heuresure.Maintenant()); err != nil {
				d.Journal.Warn("suivi des changements", "erreur", err)
			}
		}
	}
}

// nouveau : un changement à écrire.
type nouveau struct {
	Changement
	fusion bool // paquets : à ajouter au changement « paquets » récent s'il existe
}

// Tour : une comparaison à l'instant t.
func (d *Detecteur) Tour(ctx context.Context, t time.Time) error {
	if d.relire.Swap(false) {
		d.charge = false
	}
	if !d.charge {
		if err := d.charger(ctx, t); err != nil {
			return err
		}
	}
	premier := len(d.etat) == 0 // tout premier tour : on note sans rien signaler
	maj := map[string]string{}
	vues := map[string]bool{} // clés lues à ce tour (ménage des conteneurs disparus)
	var evs []nouveau
	noter := func(cle, valeur string) (avant string, connu bool) {
		vues[cle] = true
		avant, connu = d.etat[cle]
		if !connu || avant != valeur {
			maj[cle] = valeur
		}
		return avant, connu && !premier
	}
	lire := func(expr string) []alertes.Echantillon {
		e, err := d.Lecteur.Instant(ctx, expr, t)
		if err != nil {
			d.Journal.Warn("suivi des changements : lecture", "expr", expr, "erreur", err)
			return nil
		}
		return e
	}

	// Noyau d'abord : un redémarrage le cite.
	noyaux := map[string]string{} // instance → « noyau A → B »
	for _, e := range lire(`max by (instance, release) (node_uname_info)`) {
		inst, rel := e.Etiquettes.Get("instance"), e.Etiquettes.Get("release")
		if inst == "" || rel == "" {
			continue
		}
		if avant, connu := noter("noyau|"+inst, rel); connu && avant != rel {
			noyaux[inst] = "noyau " + avant + " → " + rel
		}
	}
	// Redémarrage : nouvelle heure de démarrage.
	redemarrees := map[string]bool{}
	for _, e := range lire(`max by (instance) (node_boot_time_seconds)`) {
		inst := e.Etiquettes.Get("instance")
		if inst == "" || math.IsNaN(e.Valeur) {
			continue
		}
		boot := int64(math.Round(e.Valeur))
		avant, connu := noter("boot|"+inst, strconv.FormatInt(boot, 10))
		if !connu {
			continue
		}
		if b, err := strconv.ParseInt(avant, 10, 64); err == nil && abs(boot-b) > 60 {
			detail := "Machine redémarrée"
			if n := noyaux[inst]; n != "" {
				detail += ", " + n
			}
			redemarrees[inst] = true
			evs = append(evs, nouveau{Changement: Changement{Machine: inst, Le: time.Unix(boot, 0), Type: Redemarrage, Detail: detail}})
		}
	}
	for inst, n := range noyaux { // noyau changé sans redémarrage vu (rare)
		if !redemarrees[inst] {
			evs = append(evs, nouveau{Changement: Changement{Machine: inst, Le: t, Type: Noyau, Detail: strings.ToUpper(n[:1]) + n[1:]}})
		}
	}
	// Version de l'agent : la plus récente vue.
	versions := map[string]struct {
		v string
		t float64
	}{}
	for _, e := range lire(`max by (instance, version) (timestamp(mirador_agent_info))`) {
		inst, v := e.Etiquettes.Get("instance"), e.Etiquettes.Get("version")
		if inst == "" || v == "" {
			continue
		}
		if x, ok := versions[inst]; !ok || e.Valeur > x.t {
			versions[inst] = struct {
				v string
				t float64
			}{v, e.Valeur}
		}
	}
	for inst, x := range versions {
		if avant, connu := noter("agent|"+inst, x.v); connu && avant != x.v {
			evs = append(evs, nouveau{Changement: Changement{Machine: inst, Le: t, Type: Agent,
				Detail: "mirador-agent " + avant + " → " + x.v}})
		}
	}
	evs = append(evs, d.conteneurs(lire, noter)...)
	evs = append(evs, d.paquets(lire, noter, premier, t)...)
	evs = append(evs, d.ports(lire, noter, t)...)
	evs = append(evs, d.fichiers(lire, noter, t)...)
	evs = append(evs, d.taches(lire, noter, t)...)
	evsDossiers, partis := d.dossiers(lire, noter, t)
	evs = append(evs, evsDossiers...)
	d.mu.Lock()
	signales := d.attente
	d.attente = nil
	d.mu.Unlock()
	for _, c := range signales {
		evs = append(evs, nouveau{Changement: c})
	}
	evs = d.sansDoubles(ctx, evs, t)
	disparus := d.disparus(vues, "ct|")
	fermes := d.disparus(vues, "port|")
	for _, k := range fermes { // « port|machine|port|adresse »
		p := strings.SplitN(k, "|", 4)
		if len(p) == 4 {
			evs = append(evs, nouveau{Changement: Changement{Machine: p[1], Le: t, Type: Port,
				Detail: "Port fermé : tcp/" + p[2] + texteAdresse(p[3])}})
		}
	}
	effaces := d.disparus(vues, "fic|")
	for _, k := range effaces { // « fic|machine|chemin »
		p := strings.SplitN(k, "|", 3)
		if len(p) == 3 {
			evs = append(evs, nouveau{Changement: Changement{Machine: p[1], Le: t, Type: Fichier, Detail: "Fichier supprimé : " + p[2]}})
		}
	}
	enlevees := d.disparus(vues, "tac|")
	for _, k := range enlevees { // « tac|machine|chemin »
		p := strings.SplitN(k, "|", 3)
		if len(p) == 3 {
			evs = append(evs, nouveau{Changement: Changement{Machine: p[1], Le: t, Type: Tache, Detail: "Tâche ou service supprimé : " + p[2]}})
		}
	}
	oublier := append(append(append(d.surplus(maj, vues), fermes...), effaces...), append(enlevees, partis...)...)
	// Le plus grave d'abord : une grosse mise à jour (300 paquets) ne doit pas
	// repousser un fichier SUID ou un compte dans le résumé.
	slices.SortStableFunc(evs, func(a, b nouveau) int { return rangCyber(a.Type) - rangCyber(b.Type) })
	err := d.ecrire(ctx, maj, plafonner(evs, t), disparus, oublier, t)
	if err != nil {
		for _, c := range signales { // réessayés au tour suivant
			d.Signaler(c)
		}
	}
	return err
}

// rangCyber : les types suivis par Cybersécurité d'abord, les fichiers en
// dernier parmi eux (les plus nombreux).
func rangCyber(typ string) int {
	switch {
	case typ == Fichier:
		return 1
	case slices.Contains(Cyber, typ):
		return 0
	}
	return 2
}

// fichiers : empreinte d'un fichier sensible changée (SPEC § 346). La
// dernière empreinte envoyée compte : juste après un changement, l'ancienne
// série se lit encore quelques minutes. Premier envoi d'une machine : noté
// sans rien signaler.
func (d *Detecteur) fichiers(lire func(string) []alertes.Echantillon, noter func(string, string) (string, bool), t time.Time) []nouveau {
	dernieres := empreintes(lire(`max by (instance, fichier, empreinte) (timestamp(mirador_fichier_sensible))`), "fic|")
	if len(dernieres) == 0 {
		return nil
	}
	suivies := map[string]bool{} // machines dont des fichiers étaient déjà connus
	for k := range d.etat {
		if r, ok := strings.CutPrefix(k, "fic|"); ok {
			inst, _, _ := strings.Cut(r, "|")
			suivies[inst] = true
		}
	}
	// Clés SSH : signalées « ajoutées » seulement si l'assistant root lisait
	// déjà les dossiers personnels avant (relancer le script d'installation
	// les fait toutes apparaître d'un coup).
	clesLues := map[string]bool{}
	for _, e := range lire(`max by (instance) (mirador_cles_ssh_lues)`) {
		if inst := e.Etiquettes.Get("instance"); inst != "" && e.Valeur == 1 {
			clesLues[inst] = d.etat["cles|"+inst] == "1"
			noter("cles|"+inst, "1")
		}
	}
	// Pareil pour les fichiers de clés réglés dans AuthorizedKeysFile (SPEC
	// § 402) : un assistant mis à jour les découvre tous d'un coup.
	motifLu := map[string]bool{}
	for _, e := range lire(`max by (instance) (mirador_cles_ssh_motif_lu)`) {
		if inst := e.Etiquettes.Get("instance"); inst != "" {
			motifLu[inst] = d.etat["motif|"+inst] == "1"
			noter("motif|"+inst, "1")
		}
	}
	systemeLu := map[string]bool{} // comptes, PAM… (SPEC § 511)
	for _, e := range lire(`max by (instance) (mirador_fichiers_systeme_lus)`) {
		if inst := e.Etiquettes.Get("instance"); inst != "" {
			systemeLu[inst] = d.etat["syst|"+inst] == "1"
			noter("syst|"+inst, "1")
		}
	}
	var evs []nouveau
	for k, x := range dernieres {
		p := strings.SplitN(k, "|", 3)
		_, dejaVu := d.etat[k]
		avant, _ := noter(k, x.empreinte)
		switch {
		case !dejaVu && fichierSysteme(p[2]) && !systemeLu[p[1]]:
		case !dejaVu && suivies[p[1]] && (clesLues[p[1]] || !strings.Contains(p[2], "/.ssh/")) && (motifLu[p[1]] || fichierHabituel(p[2])):
			evs = append(evs, nouveau{Changement: Changement{Machine: p[1], Le: t, Type: Fichier, Detail: "Fichier ajouté : " + p[2]}})
		case dejaVu && avant != x.empreinte:
			evs = append(evs, nouveau{Changement: Changement{Machine: p[1], Le: t, Type: Fichier, Detail: "Fichier modifié : " + p[2]}})
		}
	}
	return evs
}

// sansDoubles : un compte créé ou un mot de passe changé modifie /etc/passwd,
// /etc/group ou /etc/shadow. Si les logs l'ont déjà dit dans la demi-heure
// (l'assistant root passe toutes les 15 min), le fichier n'est pas signalé en
// plus.
func (d *Detecteur) sansDoubles(ctx context.Context, evs []nouveau, t time.Time) []nouveau {
	dits := map[string]bool{}
	for _, e := range evs { // dit à ce tour, pas encore écrit
		if e.Type == Compte || e.Type == Droits {
			dits[e.Machine] = true
		}
	}
	return slices.DeleteFunc(evs, func(e nouveau) bool {
		chemin, ok := strings.CutPrefix(e.Detail, "Fichier modifié : ")
		if e.Type != Fichier || !ok || !comptesEtMotsDePasse(chemin) {
			return false
		}
		dit, vu := dits[e.Machine]
		if !vu {
			var n int
			if err := d.DB.QueryRowContext(ctx, `SELECT count(*) FROM changements WHERE machine = ? AND type IN (?, ?) AND le >= ?`,
				e.Machine, Compte, Droits, t.Add(-30*time.Minute).Unix()).Scan(&n); err != nil {
				d.Journal.Warn("suivi des changements : comptes", "erreur", err)
			}
			dit = n > 0
			dits[e.Machine] = dit
		}
		return dit
	})
}

// fichierHabituel : suivi par toutes les versions de l'assistant root.
func fichierHabituel(chemin string) bool {
	return strings.HasPrefix(chemin, "/etc/ssh/sshd_config") || strings.HasPrefix(chemin, "/etc/sudoers") ||
		strings.HasSuffix(chemin, "/.ssh/authorized_keys") || strings.HasSuffix(chemin, "/.ssh/authorized_keys2")
}

// empreinteLue : empreinte d'un fichier et heure de son envoi.
type empreinteLue struct {
	empreinte string
	t         float64
}

// empreintes : la dernière de chaque fichier, sous la clé « prefixe
// machine|chemin ».
func empreintes(l []alertes.Echantillon, prefixe string) map[string]empreinteLue {
	out := map[string]empreinteLue{}
	for _, e := range l {
		inst, fic, emp := e.Etiquettes.Get("instance"), e.Etiquettes.Get("fichier"), e.Etiquettes.Get("empreinte")
		if inst == "" || fic == "" || emp == "" {
			continue
		}
		k := prefixe + inst + "|" + fic
		if x, ok := out[k]; !ok || e.Valeur > x.t {
			out[k] = empreinteLue{emp, e.Valeur}
		}
	}
	return out
}

// taches : ce qui se lance tout seul (cron, services systemd…, SPEC § 366).
// Comme fichiers ; « ajouté » seulement si l'agent de cette machine les
// suivait déjà au tour d'avant.
func (d *Detecteur) taches(lire func(string) []alertes.Echantillon, noter func(string, string) (string, bool), t time.Time) (evs []nouveau) {
	// Les fichiers d'abord : si cette lecture échoue, le premier inventaire
	// n'est pas noté comme fait (tout serait « ajouté » au tour suivant).
	vues := empreintes(lire(`max by (instance, fichier, empreinte) (timestamp(mirador_tache_systeme))`), "tac|")
	if len(vues) == 0 {
		return nil
	}
	suivies := map[string]bool{}
	for _, e := range lire(`max by (instance) (mirador_taches_systeme_lues)`) {
		if inst := e.Etiquettes.Get("instance"); inst != "" {
			suivies[inst] = d.etat["taches|"+inst] == "1"
			noter("taches|"+inst, "1")
		}
	}
	if len(suivies) == 0 {
		return nil
	}
	for k, x := range vues {
		p := strings.SplitN(k, "|", 3)
		_, dejaVu := d.etat[k]
		avant, _ := noter(k, x.empreinte)
		switch {
		case (dejaVu && avant != x.empreinte || !dejaVu && suivies[p[1]]) && unitesOfficielles()[p[2]+"|"+x.empreinte]:
			// Installation de mirador relancée (SPEC § 448) : gardé dans les
			// changements de la machine, sans alerte.
			evs = append(evs, nouveau{Changement: Changement{Machine: p[1], Le: t, Type: Agent, Detail: "Service de Mirador mis à jour : " + p[2]}})
		case !dejaVu && suivies[p[1]]:
			evs = append(evs, nouveau{Changement: Changement{Machine: p[1], Le: t, Type: Tache, Detail: "Tâche ou service ajouté : " + p[2]}})
		case dejaVu && avant != x.empreinte:
			evs = append(evs, nouveau{Changement: Changement{Machine: p[1], Le: t, Type: Tache, Detail: "Tâche ou service modifié : " + p[2]}})
		}
	}
	return evs
}

// Plafonds de la table changements (SPEC § 181 (revue du 10/12)) : un
// agent compromis (ports ouverts et fermés à chaque minute, heures de
// démarrage qui bougent) pouvait écrire ~2,9 millions de lignes par jour.
//   - parTourMachine : changements détaillés par machine et par tour (une
//     minute) ; au-delà, une seule ligne « N changements de plus ». Une
//     vraie machine en a 0 à 3 par tour (une mise à jour de paquets = 1) ;
//   - parMachine : lignes gardées par machine (les plus anciennes, par
//     ordre d'écriture, sont effacées). 90 jours de conservation : 5 000
//     lignes laissent ~55 changements par jour à une machine très active.
//     ~100 octets par ligne : 0,5 Mo par machine au plus.
const parTourMachine = 50

// parMachine : variable pour les tests seulement.
var parMachine = 5000

// plafonner : au plus parTourMachine changements par machine pour ce
// tour ; les suivants sont résumés en une ligne (type le plus fréquent).
func plafonner(evs []nouveau, t time.Time) []nouveau {
	parMachineVus := map[string]int{}
	for _, e := range evs {
		parMachineVus[e.Machine]++
	}
	trop := false
	for _, n := range parMachineVus {
		if n > parTourMachine {
			trop = true
		}
	}
	if !trop {
		return evs // cas normal : rien à faire
	}
	gardes := make([]nouveau, 0, len(evs))
	vus := map[string]int{}
	ecartes := map[string]map[string]int{} // machine → type → nombre
	var ordre []string                     // machines à résumer, dans l'ordre
	for _, e := range evs {
		if vus[e.Machine]++; vus[e.Machine] <= parTourMachine {
			gardes = append(gardes, e)
			continue
		}
		if ecartes[e.Machine] == nil {
			ecartes[e.Machine] = map[string]int{}
			ordre = append(ordre, e.Machine)
		}
		ecartes[e.Machine][e.Type]++
	}
	for _, m := range ordre {
		typ, total, plus := "", 0, 0
		for ty, n := range ecartes[m] {
			total += n
			if n > plus || n == plus && ty < typ {
				typ, plus = ty, n
			}
		}
		gardes = append(gardes, nouveau{Changement: Changement{Machine: m, Le: t, Type: typ,
			Detail: fmt.Sprintf("%d changements de plus, non détaillés (plafond : %d par minute)", total, parTourMachine)}})
	}
	return gardes
}

// disparus : clés « prefixe machine|… » (conteneurs « ct| », ports
// « port| ») plus lues, seulement pour
// les machines dont des conteneurs ont été lus à ce tour (une machine muette
// garde les siens). Relecture du 21/11 : les conteneurs jetables à nom
// aléatoire (docker run sans --name, CI) laissaient une clé chacun, pour
// toujours, en mémoire et en base.
func (d *Detecteur) disparus(vues map[string]bool, prefixe string) []string {
	vivantes := map[string]bool{}
	for k := range vues {
		if r, ok := strings.CutPrefix(k, prefixe); ok {
			inst, _, _ := strings.Cut(r, "|")
			vivantes[inst] = true
		}
	}
	var out []string
	for k := range d.etat {
		if r, ok := strings.CutPrefix(k, prefixe); ok && !vues[k] {
			if inst, _, _ := strings.Cut(r, "|"); vivantes[inst] {
				out = append(out, k)
			}
		}
	}
	return out
}

// conteneurs : redémarré à la main ou recréé (heure de démarrage changée
// sans que le compteur de redémarrages automatiques ait bougé).
func (d *Detecteur) conteneurs(lire func(string) []alertes.Echantillon, noter func(string, string) (string, bool)) []nouveau {
	cle := func(e alertes.Echantillon) string {
		return e.Etiquettes.Get("instance") + "|" + e.Etiquettes.Get("name")
	}
	redem := map[string]int64{}
	for _, e := range lire(`max by (instance, name) (node_docker_container_restart_count)`) {
		redem[cle(e)] = int64(e.Valeur)
	}
	images := map[string]string{}
	for _, e := range lire(`max by (instance, name, image) (node_docker_container_info)`) {
		images[cle(e)] = e.Etiquettes.Get("image")
	}
	var evs []nouveau
	for _, e := range lire(`max by (instance, name) (node_docker_container_started_timestamp_seconds)`) {
		k := cle(e)
		inst, nom := e.Etiquettes.Get("instance"), e.Etiquettes.Get("name")
		if inst == "" || nom == "" || math.IsNaN(e.Valeur) {
			continue
		}
		debut := int64(e.Valeur)
		valeur := fmt.Sprintf("%d|%d|%s", debut, redem[k], images[k])
		avant, connu := noter("ct|"+k, valeur)
		if !connu || avant == valeur {
			continue
		}
		p := strings.SplitN(avant, "|", 3)
		if len(p) != 3 {
			continue
		}
		dAvant, _ := strconv.ParseInt(p[0], 10, 64)
		rAvant, _ := strconv.ParseInt(p[1], 10, 64)
		if abs(debut-dAvant) <= 1 {
			continue // compteur ou image relus, conteneur pas redémarré
		}
		if redem[k] > rAvant {
			continue // redémarrage automatique (plantage) : déjà couvert par les alertes
		}
		detail := nom + " redémarré"
		if img := images[k]; p[2] != "" && img != "" && img != p[2] {
			detail = nom + " recréé : image " + courte(p[2]) + " → " + courte(img)
		}
		evs = append(evs, nouveau{Changement: Changement{Machine: inst, Le: time.Unix(debut, 0), Type: Conteneur, Detail: detail}})
	}
	return evs
}

// ports : port TCP ouvert sur une machine déjà connue (demande du 27/11).
// Lu dans mirador_port_ecoute (agent, relu toutes les 5 min, d'où la fenêtre
// de 10 min). Une machine vue pour la première fois ne signale rien ; un
// protocole relu autrement (http → https) n'est pas un changement.
func (d *Detecteur) ports(lire func(string) []alertes.Echantillon, noter func(string, string) (string, bool), t time.Time) []nouveau {
	var evs []nouveau
	for _, e := range lire(`max by (instance, port, adresse, protocole) (last_over_time(mirador_port_ecoute[10m]))`) {
		inst, port, adr := e.Etiquettes.Get("instance"), e.Etiquettes.Get("port"), e.Etiquettes.Get("adresse")
		if inst == "" || port == "" {
			continue
		}
		proto := e.Etiquettes.Get("protocole")
		k := "port|" + inst + "|" + port + "|" + adr
		_, dejaVu := d.etat[k]
		noter(k, proto)
		if dejaVu || len(d.etat) == 0 || !d.initialise(inst) {
			continue // déjà connu, tout premier tour, ou machine nouvelle
		}
		detail := "Port ouvert : tcp/" + port
		if proto != "" && proto != "tcp" {
			detail += " (" + proto + ")"
		}
		evs = append(evs, nouveau{Changement: Changement{Machine: inst, Le: t, Type: Port, Detail: detail + texteAdresse(adr)}})
	}
	return evs
}

// texteAdresse : « · toutes les adresses » ou « · 192.0.2.10 ».
func texteAdresse(a string) string {
	switch a {
	case "":
		return ""
	case "*":
		return " · toutes les adresses"
	}
	return " · " + a
}

// courte : « ghcr.io/home-assistant/home-assistant:2026.11.2 » →
// « home-assistant:2026.11.2 ».
func courte(image string) string {
	if i := strings.LastIndex(image, "/"); i >= 0 {
		return image[i+1:]
	}
	return image
}

// paquets : paquets installés vus pour la première fois (agent : lecture de
// dpkg.log), regroupés par machine.
func (d *Detecteur) paquets(lire func(string) []alertes.Echantillon, noter func(string, string) (string, bool), premier bool, t time.Time) []nouveau {
	type pq struct {
		nom, avant, apres string
		le                int64
	}
	parMachine := map[string][]pq{}
	for _, e := range lire(`max by (instance, package, from, to) (apt_package_installed)`) {
		inst, nom := e.Etiquettes.Get("instance"), e.Etiquettes.Get("package")
		if inst == "" || nom == "" || math.IsNaN(e.Valeur) {
			continue
		}
		le := int64(e.Valeur)
		k := "pkg|" + inst + "|" + nom + "|" + e.Etiquettes.Get("to")
		v, deja := d.etat[k]
		if !deja {
			v = strconv.FormatInt(le, 10)
		}
		noter(k, valeurPaquet(v, t))
		if deja {
			continue
		}
		if premier || !d.initialise(inst) {
			continue // machine vue pour la première fois : pas d'historique signalé
		}
		parMachine[inst] = append(parMachine[inst], pq{nom, e.Etiquettes.Get("from"), e.Etiquettes.Get("to"), le})
	}
	var evs []nouveau
	for inst, ps := range parMachine {
		sort.Slice(ps, func(i, j int) bool { return ps[i].le < ps[j].le || ps[i].le == ps[j].le && ps[i].nom < ps[j].nom })
		var noms []string
		for _, p := range ps {
			if p.avant == "" {
				noms = append(noms, p.nom+" "+p.apres+" (nouveau)")
			} else {
				noms = append(noms, p.nom+" "+p.avant+" → "+p.apres)
			}
		}
		evs = append(evs, nouveau{Changement: Changement{Machine: inst, Le: time.Unix(ps[0].le, 0), Type: Paquets,
			Detail: strings.Join(noms, ", ")}, fusion: true})
	}
	return evs
}

// initialise : la machine a déjà été vue par un tour précédent (sinon ses
// paquets des dernières 48 h ne sont pas signalés comme nouveaux).
func (d *Detecteur) initialise(inst string) bool {
	_, ok := d.etat["boot|"+inst]
	if !ok {
		_, ok = d.etat["agent|"+inst]
	}
	return ok
}

func abs(x int64) int64 {
	if x < 0 {
		return -x
	}
	return x
}
