// SPDX-License-Identifier: GPL-3.0-or-later

package collecteur

import (
	"context"
	"log/slog"
	"net/url"
	"path/filepath"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/envoi"
	"mirador-stack/internal/agent/logs"
	"mirador-stack/internal/agent/metrics"
	"mirador-stack/internal/collecteur/syslog"
	"mirador-stack/internal/gardien"
	"mirador-stack/internal/protocole"
)

// Syslog TLS du collecteur (partie 4, SPEC § 23.14) : écoute (adresse
// privée) → lot de logs (job « syslog », hôte = équipement de l'émetteur)
// → même file et même envoi que les logs de l'agent.

// Envoi d'un lot : toutes les 2 à 10 s (logs.Cadence, SPEC § 469), ou dès 512 Kio ; file de 4 Mio en mémoire.
const (
	tailleLotSyslog  = 512 << 10
	tailleFileSyslog = 4 << 20
	tailleCanal      = 1000 // 8 Mio au pire (messages de 8 Kio), quelques centaines de Ko en vrai
	// fenetreFlux : comptages des blocages entrants envoyés toutes les 10 s
	// (« en direct » sur la page Flux bloqués, SPEC § 135).
	fenetreFlux = 10 * time.Second
)

// Syslog : état du syslog dans le collecteur.
type Syslog struct {
	cfg      config.Agent
	journal  *slog.Logger
	CSR      string // demande de certificat, envoyée avec le battement
	certs    syslog.Certificats
	serveur  *syslog.Serveur // nil : pas de certificat encore
	canal    chan syslog.Ligne
	flux     syslog.CompteurFlux
	reessai  time.Duration // attente avant de rouvrir une écoute en échec (0 : reessaiEcoute)
	masque   *logs.Masqueur
	lot      *logs.Lot
	file     *envoi.File
	exp      *envoi.Expediteur
	optEnvoi envoi.Options // gardées pour PartagerRefus
	cadence  logs.Cadence
	// ecouter : l'écoute (nil : serveur.Tourner ; remplacée dans les tests).
	ecouter func(context.Context) error
}

// NouveauSyslog prépare le syslog si la configuration le demande (nil
// sinon) : clé (créée au premier démarrage), demande de certificat,
// certificat reçu du serveur. Sans certificat valable, l'écoute n'ouvre pas
// (TLS obligatoire) : elle ouvrira au redémarrage qui suit sa réception.
func NouveauSyslog(cfg config.Agent, token string, journal *slog.Logger) (*Syslog, error) {
	sc := cfg.Collecteur.Syslog
	if sc == nil {
		return nil, nil
	}
	s := &Syslog{cfg: cfg, journal: journal, canal: make(chan syslog.Ligne, tailleCanal)}
	cles, err := syslog.ChargerCles(filepath.Join(filepath.Dir(cfg.FichierConfigDistante), "syslog.key"))
	if err != nil {
		return nil, err
	}
	if s.CSR, err = syslog.DemandeCertificat(cles.Demandee, sc.NomCertificat); err != nil {
		return nil, err
	}
	if err := cles.Recevoir(sc.Certificat); err != nil {
		journal.Warn("syslog : nouvelle clé pas encore rangée, nouvel essai au prochain démarrage", "erreur", err)
	}
	if sc.Certificat == "" {
		journal.Info("syslog : en attente du certificat (demande envoyée au serveur)", "nom", sc.NomCertificat)
	} else if err := s.certs.Definir(sc.Certificat, cles.EnService, sc.NomCertificat, time.Now()); err != nil {
		journal.Warn("syslog : certificat reçu inutilisable, nouvelle demande envoyée au serveur", "erreur", err)
	}
	if s.certs.Fin().IsZero() {
		return s, nil
	}
	if s.masque, err = logs.NewMasqueur(cfg.Masquage, cfg.MasquagePerso); err != nil {
		return nil, err
	}
	s.serveur, err = syslog.Nouveau(syslog.Options{Ecoute: sc.Ecoute, Emetteurs: sc.Emetteurs, GarderFilterlog: sc.GarderFilterlog,
		Debit: sc.Debit, Rafale: sc.Rafale, Certificat: s.certs.Obtenir, Journal: journal, Sortie: s.sortie, Flux: &s.flux})
	if err != nil {
		return nil, err
	}
	s.lot = logs.NewLot("", "syslog", "", "", tailleLotSyslog)
	s.file = envoi.NewFile(tailleFileSyslog)
	s.optEnvoi = envoi.Options{URL: urlLogs(cfg.URLLogs), Token: token,
		Entetes: cfg.EntetesMachine(map[string]string{"Content-Type": "application/stream+json", "Content-Encoding": "gzip"}),
		Journal: journal, Reponse: s.cadence.Reponse}
	s.exp = envoi.NewExpediteur(s.file, s.optEnvoi)
	return s, nil
}

// PartagerRefus (revue du 29/11, A6) : le syslog suit le même « token
// refusé » que les métriques et le battement (envois espacés à 5 min, une
// erreur par heure). À appeler avant Tourner.
func (s *Syslog) PartagerRefus(r *envoi.Refus) {
	if s == nil || s.file == nil || r == nil {
		return
	}
	s.optEnvoi.Refus = r
	s.exp = envoi.NewExpediteur(s.file, s.optEnvoi)
}

// AttendreFinEnvoi (revue du 29/11, A2) : attend la fin de la boucle
// d'envoi (au plus delai) avant Sauver, pour qu'un lot en cours d'envoi
// ne soit pas aussi écrit sur disque puis renvoyé au démarrage.
func (s *Syslog) AttendreFinEnvoi(delai time.Duration) bool {
	if s == nil || s.exp == nil {
		return true
	}
	return s.exp.Attendre(delai)
}

// urlLogs : mêmes paramètres que les logs de l'agent (flux, heure, message).
func urlLogs(brute string) string {
	u, err := url.Parse(brute)
	if err != nil {
		return brute
	}
	q := u.Query()
	q.Set("_stream_fields", "host,job,site,env,level,ident")
	q.Set("_time_field", "_time")
	q.Set("_msg_field", "_msg")
	u.RawQuery = q.Encode()
	return u.String()
}

// reessaiEcoute : attente avant de rouvrir une écoute syslog en échec.
const reessaiEcoute = 30 * time.Second

// attenteArretEcoute : à l'arrêt, attente au plus de la fin de l'écoute
// (connexions fermées, dernières lignes posées dans le canal).
const attenteArretEcoute = 5 * time.Second

// sortie : file d'attente vers le lot (jamais bloquante : pleine, la ligne
// est perdue et comptée par le serveur syslog).
func (s *Syslog) sortie(l syslog.Ligne) bool {
	select {
	case s.canal <- l:
		return true
	default:
		return false
	}
}

// Tourner : écoute, mise en lot et envoi jusqu'à l'arrêt de ctx ; l'envoi
// continue jusqu'à l'arrêt de ctxEnvoi.
func (s *Syslog) Tourner(ctx, ctxEnvoi context.Context) {
	if s.serveur == nil {
		return
	}
	go s.exp.Tourner(ctxEnvoi)
	// Écoute impossible (adresse pas encore posée au démarrage, DHCP lent,
	// port pris…) ou arrêtée : nouvel essai toutes les 30 s (relecture du
	// 21/11 : une seule erreur, puis plus de syslog jusqu'au redémarrage).
	// Une erreur qui se répète n'est écrite qu'une fois.
	reessai := s.reessai
	if reessai <= 0 {
		reessai = reessaiEcoute
	}
	ecouter := s.ecouter
	if ecouter == nil {
		ecouter = s.serveur.Tourner
	}
	// ecouteFinie : fermé quand l'écoute et ses connexions sont arrêtées
	// (serveur.Tourner attend la fin de ses connexions).
	ecouteFinie := make(chan struct{})
	go func() {
		defer close(ecouteFinie)
		derniere := ""
		for {
			err := ecouter(ctx)
			if ctx.Err() != nil {
				return
			}
			if err != nil && err.Error() != derniere {
				derniere = err.Error()
				s.journal.Error("syslog : écoute impossible ou arrêtée, nouvel essai toutes les 30 s", "erreur", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(reessai):
			}
		}
	}()
	t := time.NewTicker(time.Second)
	defer t.Stop()
	dernier := time.Now()
	tf := time.NewTicker(fenetreFlux)
	defer tf.Stop()
	for {
		select {
		case <-tf.C:
			s.envoyerFlux()
		case l := <-s.canal:
			s.ajouterLigne(l)
			if s.lot.Plein() {
				s.vider()
			}
		case <-t.C:
			if time.Since(dernier) >= s.cadence.Attente(s.lot.Urgent()) {
				s.vider()
				dernier = time.Now()
			}
		case <-ctx.Done():
			// Revue du 16/12, SPEC § 230.3 : attendre l'arrêt de l'écoute
			// (au plus attenteArretEcoute) avant la vidange finale. Avant,
			// une connexion qui finissait sa ligne la posait dans le canal
			// APRÈS la vidange : perdue.
			select {
			case <-ecouteFinie:
			case <-time.After(attenteArretEcoute):
			}
			// Lignes encore dans la file : mises dans le dernier lot
			// (relecture du 21/11 : jusqu'à 1 000 perdues à l'arrêt).
			for {
				select {
				case l := <-s.canal:
					s.ajouterLigne(l)
					continue
				default:
				}
				break
			}
			s.envoyerFlux()
			s.vider()
			return
		}
	}
}

// ajouterLigne : masquée puis mise dans le lot. Une ligne qui fait échouer le
// masquage est perdue seule (SPEC § 557).
func (s *Syslog) ajouterLigne(l syslog.Ligne) {
	defer gardien.Rattraper("syslog")
	s.lot.Ajouter(l.Heure, s.masque.Masquer(l.Texte), champsLigne(l))
}

// champsLigne : champs d'une ligne reçue. SPEC § 181 (revue du 10/12) :
// « ident » repassé par NettoyerApp (déjà fait à la lecture : défense en
// profondeur), jamais égal à protocole.IdentFlux ni commençant par
// « mirador- » : seul envoyerFlux écrit des lignes de comptage, que le
// serveur compte (jusqu'à 1 000 000 de blocages par ligne).
func champsLigne(l syslog.Ligne) logs.Champs {
	return logs.Champs{{"host", l.Hote}, {"ident", syslog.NettoyerApp(l.App)}, {"level", l.Niveau}}
}

// envoyerFlux : comptages des blocages entrants de la fenêtre écoulée, mis
// dans le lot (lignes écrites par le collecteur lui-même : pas de masquage,
// le serveur les compte sans les ranger dans les logs).
func (s *Syslog) envoyerFlux() {
	for _, l := range s.flux.Vider(time.Now()) {
		s.lot.Ajouter(l.Heure, l.Texte, logs.Champs{{"host", l.Hote}, {"ident", protocole.IdentFlux}, {"level", "info"}})
		if s.lot.Plein() {
			s.vider()
		}
		s.lot.Presser() // page Flux bloqués « en direct »
	}
}

// Vider : attend (au plus delai) que les lots syslog en file soient partis.
// Sans syslog (s nil ou non configuré) : rien.
func (s *Syslog) Vider(delai time.Duration) {
	if s == nil || s.file == nil {
		return
	}
	fin := time.Now().Add(delai)
	for time.Now().Before(fin) {
		if lots, _, _ := s.file.Etat(); lots == 0 {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// ActiverTamponDisque (SPEC § 100, revue du 29/11, A3) : les lots syslog
// qui ne tiennent plus dans la file en mémoire (4 Mio) pendant une coupure
// vont sur disque, comme les logs de l'agent : 30 % du quota (70 % pour
// les métriques, voir agent.ActiverTamponDisque), dans
// <DossierTampon>/logs. Appelé par mirador-collector au démarrage
// seulement (jamais par les tests). Sans syslog ou sans écoute : rien.
func (s *Syslog) ActiverTamponDisque() {
	if s == nil || s.file == nil || s.cfg.TamponDisque <= 0 || s.cfg.DossierTampon == "" {
		return
	}
	d, err := envoi.OuvrirDebord(filepath.Join(s.cfg.DossierTampon, "logs"), int64(s.cfg.TamponDisque)*3/10, tailleFileSyslog)
	if err != nil {
		s.journal.Warn("syslog : tampon disque indisponible", "erreur", err)
		return
	}
	s.file.AvecDisque(d)
}

// Sauver : à appeler APRÈS l'arrêt des envois (comme agent.Sauver). Les
// lots syslog encore en mémoire vont sur le tampon disque (s'il est
// activé) et partiront au prochain démarrage.
func (s *Syslog) Sauver() {
	if s == nil || s.file == nil {
		return
	}
	s.file.Sauver()
}

func (s *Syslog) vider() {
	if donnees, n := s.lot.Vider(); n > 0 {
		if !s.file.Ajouter(donnees) {
			s.journal.Warn("syslog : lot trop gros pour la file, abandonné", "lignes", n)
		}
	}
}

// Collecteur de mesures du syslog.
func (s *Syslog) Nom() string { return "syslog" }
func (s *Syslog) Lent() bool  { return false }

func (s *Syslog) Collecter(b *metrics.Batch) error {
	if fin := s.certs.Fin(); !fin.IsZero() {
		b.Add("mirador_collecteur_syslog_certificat_fin_timestamp_seconds", float64(fin.Unix()))
	}
	if s.serveur == nil {
		b.Add("mirador_collecteur_syslog_ecoute", 0)
		return nil
	}
	ouverte := 0.0
	if s.serveur.Ouverte() {
		ouverte = 1
	}
	b.Add("mirador_collecteur_syslog_ecoute", ouverte)
	e := s.serveur.Etat()
	b.Add("mirador_collecteur_syslog_connexions", float64(e.Connexions))
	for eq, n := range e.Lignes {
		b.Add("mirador_collecteur_syslog_lignes_total", float64(n), metrics.L("equipement", eq))
	}
	total, perdus := s.flux.Totaux()
	b.Add("mirador_collecteur_flux_bloques_total", float64(total))
	b.Add("mirador_collecteur_flux_bloques_perdus_total", float64(perdus))
	for _, motif := range syslog.Motifs {
		b.Add("mirador_collecteur_syslog_refus_total", float64(e.Refus[motif]), metrics.L("motif", motif))
	}
	s.metriquesFile(b)
	return nil
}

// metriquesFile : file d'envoi du syslog, avec les MÊMES séries que les
// logs de l'agent (internal/agent/logs.go) : la page « Coupures » lit
// mirador_logs_queue_dropped_total pour toutes les machines (revue du
// 29/11, A3). Le collecteur n'a pas de logs de journal (pas de chaîne de
// logs dans l'agent embarqué) : aucune série en double.
func (s *Syslog) metriquesFile(b *metrics.Batch) {
	lots, octets, jetes := s.file.Etat()
	b.Add("mirador_logs_queue_batches", float64(lots))
	b.Add("mirador_logs_queue_bytes", float64(octets))
	b.Add("mirador_logs_queue_dropped_total", float64(jetes))
	b.Add("mirador_logs_send_total", float64(s.exp.Envoyes.Load()), metrics.L("result", "ok"))
	b.Add("mirador_logs_send_total", float64(s.exp.Echecs.Load()), metrics.L("result", "error"))
	b.Add("mirador_logs_send_total", float64(s.exp.Rejetes.Load()), metrics.L("result", "rejected"))
	b.Add("mirador_logs_sent_bytes_total", float64(s.exp.OctetsEnvoy.Load()))
	// Tampon disque des logs : même série que l'agent (flux="logs").
	b.Add("mirador_agent_tampon_disque_octets", float64(s.file.OctetsDisque()), metrics.L("flux", "logs"))
	b.Add("mirador_agent_tampon_disque_max_octets", float64(s.file.QuotaDisque()), metrics.L("flux", "logs"))
}
