// SPDX-License-Identifier: GPL-3.0-or-later

package logs

import (
	"regexp"
	"strings"
	"sync"
	"time"

	"mirador-stack/internal/agent/journal"
	"mirador-stack/internal/agent/metrics"
	"mirador-stack/internal/protocole"
)

// Options du traitement.
type Options struct {
	Bruit  string  // expression des lignes jetées
	Debit  float64 // lignes par seconde autorisées (200)
	Rafale float64 // rafale autorisée (500)
	Masque *Masqueur
}

// Traitement filtre, masque et compte les entrées, puis les ajoute au lot.
// Il est appelé par la goroutine de lecture ; les compteurs sont lus par la
// goroutine de collecte des métriques (d'où le verrou).
type Traitement struct {
	opt       Options
	bruit     *filtreBruit
	lot       *Lot // journal
	lotDocker *Lot // conteneurs (nil si pas de Docker)

	mu       sync.Mutex
	jetons   float64
	derniere time.Time
	// horloge : heure réelle pour la limite de débit (relecture du 21/11 :
	// l'heure des lignes servait, et une seule ligne datée dans le futur
	// bloquait la recharge des jetons). Remplacée dans les tests.
	horloge func() time.Time
	// Connexions SSH réussies (demande du 27/11) : envoi au serveur.
	signaler   func(protocole.EvenementAgent)
	connexions map[string]time.Time // adresse|utilisateur → dernier envoi

	// Compteurs (alertes de logs calculées par l'agent, SPEC.md § 4.6 bis).
	parNiveau     [8]uint64
	jetes         map[string]uint64 // motif → lignes jetées
	echecsSSH     uint64
	erreursDisque uint64
	oom           map[string]uint64 // processus tué → nombre
	plantages     map[string]uint64 // conteneur → lignes panic/FATAL/segfault
	plantageLe    map[string]time.Time
	lignesDocker  uint64
	secrets       comptesSecrets // SPEC § 429
}

// NewTraitement crée le traitement ; lot reçoit les lignes gardées du journal,
// lotDocker celles des conteneurs (peut être nil).
func NewTraitement(opt Options, lot, lotDocker *Lot) *Traitement {
	t := &Traitement{
		lotDocker:  lotDocker,
		plantages:  map[string]uint64{},
		plantageLe: map[string]time.Time{},
		secrets:    comptesSecrets{},
		opt:        opt,
		lot:        lot,
		jetons:     opt.Rafale,
		jetes:      map[string]uint64{},
		oom:        map[string]uint64{},
		connexions: map[string]time.Time{},
		horloge:    time.Now,
	}
	if opt.Bruit != "" {
		t.bruit = nouveauFiltreBruit(opt.Bruit) // validée par la configuration
	}
	return t
}

// Motifs des compteurs (figés dans le code, pas d'expression libre).
var (
	reEchecSSH = regexp.MustCompile(`Failed password|Invalid user|authentication failure`)
	// reConnexionSSH : « Accepted publickey for admin from 198.51.100.23 port 52344 ssh2 ».
	// Méthode : « / » compris (« keyboard-interactive/pam » : clé et code,
	// revue du 25/12). Adresse IPv6 locale : suivie de sa carte (« %eth0 »).
	reConnexionSSH = regexp.MustCompile(`^Accepted ([a-z/-]{1,48}) for ([^ ]{1,64}) from ([0-9A-Fa-f:.]{2,45})(?:%[^ ]{1,32})? port `)
	reErreurDisque = regexp.MustCompile(`I/O error|medium error|EXT4-fs error|XFS .*error|Buffer I/O error`)
	reOOM          = regexp.MustCompile(`Out of memory: Killed process \d+ \(([^)]{1,64})\)|oom-kill:.*task=([^,]{1,64}),`)
)

// maxProcessusOOM : au-delà, les nouveaux noms sont comptés sous « autre »
// (protection contre l'explosion du nombre de séries).
const maxProcessusOOM = 50

// Traiter : appelé pour chaque entrée lue dans le journal.
func (t *Traitement) Traiter(e *journal.Entree) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if e.Priorite >= 0 && e.Priorite < len(t.parNiveau) {
		t.parNiveau[e.Priorite]++
	}
	t.compter(e)

	if t.bruit != nil && t.bruit.Correspond(e.Message) {
		t.jetes["bruit"]++
		return
	}
	if !t.jeton(t.horloge()) {
		t.jetes["debit"]++
		return
	}
	msg := e.Message
	if t.opt.Masque != nil {
		var genre string
		if msg, genre = t.opt.Masque.MasquerVoir(msg); genre != "" {
			t.noterSecret("journal", programme(e), genre)
		}
	}
	t.lot.Ajouter(e.Temps, msg, Champs{{"unit", e.Unite}, {"level", e.Niveau()}, {"ident", e.Ident}})
}

// reCrashConteneur : signes d'un programme qui plante (règle ConteneurEnBoucle).
var reCrashConteneur = regexp.MustCompile(`panic:|FATAL|Segmentation fault`)

// maxConteneursCompteurs : au-delà, les nouveaux conteneurs sont comptés sous « autre ».
const maxConteneursCompteurs = 200

// oubliPlantages : compteur d'un conteneur oublié après ce temps sans
// ligne de plantage.
const oubliPlantages = 24 * time.Hour

// TraiterDocker : appelé pour chaque ligne d'un conteneur. Même filtrage,
// même limite de débit (partagée avec le journal, comme Alloy) et même
// masquage que le journal.
func (t *Traitement) TraiterDocker(temps time.Time, msg, conteneur, flux string) {
	if t.lotDocker == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.lignesDocker++
	if reCrashConteneur.MatchString(msg) {
		nom := conteneur
		if _, connu := t.plantages[nom]; !connu && len(t.plantages) >= maxConteneursCompteurs {
			nom = "autre"
		}
		t.plantages[nom]++
		t.plantageLe[nom] = t.horloge()
	}
	if t.bruit != nil && t.bruit.Correspond(msg) {
		t.jetes["bruit"]++
		return
	}
	if !t.jeton(t.horloge()) {
		t.jetes["debit"]++
		return
	}
	if t.opt.Masque != nil {
		var genre string
		if msg, genre = t.opt.Masque.MasquerVoir(msg); genre != "" {
			t.noterSecret("docker", conteneur, genre)
		}
	}
	t.lotDocker.Ajouter(temps, msg, Champs{{"container", conteneur}, {"stream", flux}})
}

// compter met à jour les compteurs qui servent aux alertes. Ils sont
// calculés AVANT le filtrage : une ligne jetée pour le débit compte quand même.
func (t *Traitement) compter(e *journal.Entree) {
	switch {
	case ligneSSH(e):
		if reEchecSSH.MatchString(e.Message) {
			t.echecsSSH++
		} else if m := reConnexionSSH.FindStringSubmatch(e.Message); m != nil {
			t.connexionSSH(m[3], m[2], m[1], e.Temps)
		}
	case ligneNoyau(e):
		if reErreurDisque.MatchString(e.Message) {
			t.erreursDisque++
		}
		if m := reOOM.FindStringSubmatch(e.Message); m != nil {
			nom := m[1]
			if nom == "" {
				nom = m[2]
			}
			if _, connu := t.oom[nom]; !connu && len(t.oom) >= maxProcessusOOM {
				nom = "autre"
			}
			t.oom[nom]++
		}
	}
}

// Origine des lignes comptées (SPEC § 181 (revue du 10/12)) :
// SYSLOG_IDENTIFIER est déclaré par le programme qui écrit ; tout compte
// local fabriquait un faux « Accepted password for root » (logger -t sshd)
// ou gonflait les compteurs OOM et erreurs disque (logger -t kernel). Sous
// journald, seuls les champs fixés par journald comptent :
//   - noyau : _TRANSPORT=kernel (lignes lues dans /dev/kmsg) ;
//   - sshd : _UID=0 (donné par le noyau : seul root peut l'avoir) ET
//     programme sshd (_COMM) ou unité ssh* (_SYSTEMD_UNIT). _COMM seul ne
//     suffit pas : un programme peut changer son propre nom.
// Le compteur OOM principal reste oom_kill de /proc/vmstat (paquet veille).
// Autres sources (fichier syslog de FreeBSD, journaux Windows) : pas de
// champ sûr, l'identifiant déclaré reste le seul indice.

// programmesSSH : noms de sshd (OpenSSH 9.8 et suivants : sshd-session,
// sshd-auth).
var programmesSSH = map[string]bool{"sshd": true, "sshd-session": true, "sshd-auth": true}

// ligneSSH : ligne écrite par sshd.
func ligneSSH(e *journal.Entree) bool {
	if e.Journald {
		return e.UID == "0" && (programmesSSH[e.Comm] || strings.HasPrefix(e.Unite, "ssh"))
	}
	return e.Ident == "sshd" || strings.HasPrefix(e.Unite, "ssh")
}

// ligneNoyau : ligne écrite par le noyau.
func ligneNoyau(e *journal.Entree) bool {
	if e.Journald {
		return e.Transport == "kernel"
	}
	return e.Transport == "kernel" || e.Ident == "kernel"
}

// connexionSSH : connexion réussie signalée au serveur (demande du 27/11),
// une fois par adresse et utilisateur toutes les 10 min (un outil qui se
// connecte chaque minute n'envoie pas un événement par connexion). Sous
// t.mu ; l'envoi lui-même ne bloque pas (Lien.Signaler part à côté).
func (t *Traitement) connexionSSH(adresse, utilisateur, methode string, le time.Time) {
	if t.signaler == nil {
		return
	}
	cle := adresse + "|" + utilisateur
	maintenant := t.horloge()
	if d, ok := t.connexions[cle]; ok && maintenant.Sub(d) < 10*time.Minute {
		return
	}
	if len(t.connexions) >= maxConnexionsSSH {
		for k, d := range t.connexions {
			if maintenant.Sub(d) >= 10*time.Minute {
				delete(t.connexions, k)
			}
		}
		if len(t.connexions) >= maxConnexionsSSH {
			return // rafale d'adresses : le compteur d'échecs couvre l'attaque
		}
	}
	t.connexions[cle] = maintenant
	if le.IsZero() {
		le = maintenant
	}
	t.signaler(protocole.EvenementAgent{Type: protocole.EvenementSSH, Objet: adresse,
		Texte: utilisateur + " · " + methode, Le: le.UnixMilli()})
}

// maxConnexionsSSH : adresses et utilisateurs retenus (dix minutes).
const maxConnexionsSSH = 256

// SignalerConnexions : fonction appelée pour chaque connexion SSH réussie
// (nil : rien n'est signalé, agent sans serveur).
func (t *Traitement) SignalerConnexions(f func(protocole.EvenementAgent)) {
	t.mu.Lock()
	t.signaler = f
	t.mu.Unlock()
}

// jeton applique la limite de débit (seau à jetons) : Debit lignes par
// seconde, avec une rafale possible de Rafale lignes.
func (t *Traitement) jeton(maintenant time.Time) bool {
	if t.opt.Debit <= 0 {
		return true
	}
	if !t.derniere.IsZero() {
		ecoule := maintenant.Sub(t.derniere).Seconds()
		if ecoule > 0 {
			t.jetons = min(t.opt.Rafale, t.jetons+ecoule*t.opt.Debit)
		}
	}
	if maintenant.After(t.derniere) {
		t.derniere = maintenant
	}
	if t.jetons < 1 {
		return false
	}
	t.jetons--
	return true
}

// Metriques ajoute les compteurs au lot de métriques (appelé à chaque cycle).
func (t *Traitement) Metriques(b *metrics.Batch) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for p, n := range t.parNiveau {
		if n > 0 {
			niv := (&journal.Entree{Priorite: p}).Niveau()
			b.Add("mirador_logs_lines_total", float64(n), metrics.L("level", niv))
		}
	}
	for motif, n := range t.jetes {
		b.Add("mirador_logs_dropped_total", float64(n), metrics.L("reason", motif))
	}
	if t.lotDocker != nil {
		b.Add("mirador_logs_docker_lines_total", float64(t.lignesDocker))
	}
	// Conteneur sans ligne de plantage depuis 24 h (souvent supprimé, ou
	// recréé sous un autre nom) : compteur oublié, la série n'est plus
	// envoyée (relecture du 21/11 : 200 au plus, gardés pour toujours).
	// Une règle sur ce compteur doit regarder moins de 24 h (increase).
	maintenant := t.horloge()
	for nom, n := range t.plantages {
		if maintenant.Sub(t.plantageLe[nom]) > oubliPlantages {
			delete(t.plantages, nom)
			delete(t.plantageLe, nom)
			continue
		}
		b.Add("mirador_logs_container_crash_lines_total", float64(n), metrics.L("container", nom))
	}
	t.secrets.envoyer(b, maintenant)
	b.Add("mirador_logs_ssh_auth_failures_total", float64(t.echecsSSH))
	b.Add("mirador_logs_kernel_disk_errors_total", float64(t.erreursDisque))
	for nom, n := range t.oom {
		b.Add("mirador_logs_oom_kills_total", float64(n), metrics.L("process", nom))
	}
	if t.opt.Masque != nil {
		b.Add("mirador_logs_masked_total", float64(t.opt.Masque.Masquees.Load()))
	}
}
