// SPDX-License-Identifier: GPL-3.0-or-later

package syslog

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"mirador-stack/internal/collecteur/debit"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/gardien"
)

// Ligne : un message reçu, prêt à envoyer. Hote est l'équipement de
// l'émetteur (liste des émetteurs), jamais ce que dit le message.
type Ligne struct {
	Hote, App, Niveau, Texte string
	Heure                    time.Time
}

// Options du serveur syslog.
type Options struct {
	Ecoute          string
	Emetteurs       []config.Emetteur
	GarderFilterlog bool
	Debit, Rafale   float64
	// Certificat : certificat TLS courant (rechargé sans couper les
	// connexions : appelé à chaque poignée de main).
	Certificat func(*tls.ClientHelloInfo) (*tls.Certificate, error)
	// Sortie reçoit chaque ligne ; false = file pleine (ligne perdue, comptée).
	Sortie func(Ligne) bool
	// Flux : comptage des blocages entrants lus dans filterlog (SPEC § 135) ;
	// nil : pas de comptage.
	Flux       *CompteurFlux
	Journal    *slog.Logger
	Maintenant func() time.Time
}

// Limites (SPEC § 23.3).
const (
	MaxConnexions       = 32
	MaxConnexionsParIP  = 4
	DelaiInactivite     = 5 * time.Minute
	DelaiPoigneeDeMain  = 10 * time.Second
	tailleTamponLecture = 16 << 10
	ecartHeureMaxPasse  = 24 * time.Hour
	ecartHeureMaxFutur  = 5 * time.Minute
	// Lignes filterlog (revue du 28/11) : débit à part, PAR ADRESSE IP de
	// l'émetteur, vérifié AVANT le comptage des blocages. Un équipement
	// d'une plage (jusqu'à /8) ne peut plus gonfler sans limite les
	// comptages ; un pare-feu bavard ne mange toujours pas le débit de ses
	// autres journaux (seau séparé). multipleFilterlog fois le débit d'un
	// équipement : un pare-feu journalise beaucoup plus que le reste.
	multipleFilterlog = 10
	// maxSeauxIP : adresses suivies à la fois (mémoire bornée : ~100 o
	// chacune). Une adresse muette depuis oubliSeauIP est oubliée.
	maxSeauxIP  = 1024
	oubliSeauIP = time.Minute
	// SPEC § 181 (revue du 10/12) : un équipement déclaré par une plage
	// (« 192.168.1.0/24 ») avait un seul seau et ses hôtes pouvaient
	// prendre toutes les connexions : un hôte bavard étouffait les autres.
	// MaxConnexionsParEquipement : connexions d'un équipement au plus (la
	// moitié du total : un équipement ne bloque plus les autres) ;
	// partIPPlage : dans une plage, chaque adresse a en plus son propre seau
	// de débit (débit et rafale de l'équipement divisés par partIPPlage).
	MaxConnexionsParEquipement = MaxConnexions / 2
	partIPPlage                = 4
	// maxIdentsHeure : noms de programme (« ident », champ de flux côté
	// serveur) différents par équipement et par heure ; au-delà, « autre »
	// (SPEC § 181 : un émetteur qui change d'APP-NAME à chaque message
	// créait des millions de flux).
	maxIdentsHeure = 50
	IdentAutre     = "autre"
)

// Motifs de refus comptés (métrique mirador_collecteur_syslog_refus_total).
const (
	RefusEmetteur  = "emetteur_inconnu"
	RefusConnexion = "trop_de_connexions"
	RefusTLS       = "tls"
	RefusTrame     = "trame"
	RefusFormat    = "format"
	RefusDebit     = "debit"
	RefusFilterlog = "filterlog"
	RefusFile      = "file_pleine"
)

// Motifs : tous les motifs (ordre d'affichage).
var Motifs = []string{RefusEmetteur, RefusConnexion, RefusTLS, RefusTrame, RefusFormat, RefusDebit, RefusFilterlog, RefusFile}

// Règles d'adresses (remplaçables dans les tests seulement : écoute et
// émetteurs en 127.0.0.1).
var (
	adresseAutorisee = config.AdressePrivee
	lireEmetteur     = config.LireEmetteur
)

type emetteur struct {
	reseau  netip.Prefix
	machine string
}

// identsHeure : noms de programme vus pour un équipement depuis debut.
type identsHeure struct {
	debut time.Time
	vus   map[string]struct{}
}

// Serveur : écoute syslog TLS.
type Serveur struct {
	opt       Options
	emetteurs []emetteur

	mu         sync.Mutex
	parIP      map[netip.Addr]int
	parMachine map[string]int // connexions par équipement
	seaux      map[string]*seau
	seauxIP    map[netip.Addr]*seau // filterlog : un seau par adresse IP
	// plages : équipements déclarés par une plage d'adresses (au moins une
	// entrée), et seaux par adresse de leurs émetteurs (SPEC § 181).
	plages      map[string]bool
	seauxSource map[netip.Addr]*seau
	idents      map[string]*identsHeure // par équipement
	lignes      map[string]uint64       // par équipement
	actives     atomic.Int64
	ouverte     atomic.Bool // écoute ouverte en ce moment (mesure)
	refus       map[string]*atomic.Uint64
	ecoute      net.Addr
	pret        chan struct{}
	pretUnef    sync.Once
}

// Nouveau prépare le serveur (adresse et émetteurs vérifiés).
func Nouveau(opt Options) (*Serveur, error) {
	if opt.Maintenant == nil {
		opt.Maintenant = time.Now
	}
	if opt.Debit <= 0 {
		opt.Debit = config.SyslogDebitDefaut
	}
	if opt.Rafale <= 0 {
		opt.Rafale = config.SyslogRafaleDefaut
	}
	hote, _, err := net.SplitHostPort(opt.Ecoute)
	if err != nil {
		return nil, err
	}
	a, err := netip.ParseAddr(hote)
	if err != nil || !adresseAutorisee(a) {
		// Défense en profondeur (déjà vérifié dans la configuration) : jamais
		// d'écoute sur une adresse publique ni sur toutes les adresses.
		return nil, fmt.Errorf("syslog : écoute refusée sur %q (adresse privée du LAN seulement)", opt.Ecoute)
	}
	s := &Serveur{opt: opt, parIP: map[netip.Addr]int{}, parMachine: map[string]int{}, seaux: map[string]*seau{},
		seauxIP: map[netip.Addr]*seau{}, plages: map[string]bool{}, seauxSource: map[netip.Addr]*seau{},
		idents: map[string]*identsHeure{}, lignes: map[string]uint64{}, refus: map[string]*atomic.Uint64{}, pret: make(chan struct{})}
	for _, m := range Motifs {
		s.refus[m] = &atomic.Uint64{}
	}
	for _, e := range opt.Emetteurs {
		p, err := lireEmetteur(e.Adresse)
		if err != nil {
			return nil, err
		}
		s.emetteurs = append(s.emetteurs, emetteur{reseau: p, machine: e.Machine})
		if p.Bits() < p.Addr().BitLen() {
			s.plages[e.Machine] = true
		}
	}
	return s, nil
}

// machineDe : équipement de l'adresse (le réseau le plus précis l'emporte).
func (s *Serveur) machineDe(a netip.Addr) string {
	a = a.Unmap()
	s.mu.Lock()
	defer s.mu.Unlock()
	best, bits := "", -1
	for _, e := range s.emetteurs {
		if e.reseau.Contains(a) && e.reseau.Bits() > bits {
			best, bits = e.machine, e.reseau.Bits()
		}
	}
	return best
}

// Pret : fermé quand l'écoute est ouverte (tests).
func (s *Serveur) Pret() <-chan struct{} { return s.pret }

// Adresse : adresse réellement écoutée (tests : port 0).
func (s *Serveur) Adresse() net.Addr { return s.ecoute }

// Tourner écoute jusqu'à l'arrêt du contexte.
// Ouverte : l'écoute est ouverte en ce moment.
func (s *Serveur) Ouverte() bool { return s.ouverte.Load() }

func (s *Serveur) Tourner(ctx context.Context) error {
	var lc net.ListenConfig
	l, err := lc.Listen(ctx, "tcp", s.opt.Ecoute)
	if err != nil {
		return fmt.Errorf("syslog : écoute impossible sur %s : %w", s.opt.Ecoute, err)
	}
	s.ecoute = l.Addr()
	s.ouverte.Store(true)
	defer s.ouverte.Store(false)
	s.pretUnef.Do(func() { close(s.pret) })
	if s.opt.Journal != nil {
		s.opt.Journal.Info("syslog TLS : écoute ouverte", "adresse", l.Addr().String(), "emetteurs", len(s.emetteurs))
	}
	go func() { <-ctx.Done(); _ = l.Close() }()
	cfgTLS := &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: s.opt.Certificat}
	var wg sync.WaitGroup
	defer wg.Wait()
	for {
		conn, err := l.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			if errors.Is(err, net.ErrClosed) {
				return err
			}
			time.Sleep(100 * time.Millisecond) // erreur passagère (trop de fichiers ouverts…)
			continue
		}
		ip := adresseDe(conn.RemoteAddr())
		machine := s.machineDe(ip)
		if machine == "" {
			// Émetteur inconnu : fermé avant toute poignée de main TLS.
			s.refus[RefusEmetteur].Add(1)
			_ = conn.Close()
			continue
		}
		if !s.prendrePlace(ip, machine) {
			s.refus[RefusConnexion].Add(1)
			_ = conn.Close()
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer s.rendrePlace(ip, machine)
			defer gardien.Rattraper("syslog : " + machine) // cette connexion seulement
			s.servir(ctx, tls.Server(conn, cfgTLS), machine, ip)
		}()
	}
}

func adresseDe(a net.Addr) netip.Addr {
	if t, ok := a.(*net.TCPAddr); ok {
		ip, _ := netip.AddrFromSlice(t.IP)
		return ip.Unmap()
	}
	return netip.Addr{}
}

// prendrePlace : une connexion de plus pour ip (équipement machine) ;
// cartes bornées par les connexions actives (32 entrées au plus).
func (s *Serveur) prendrePlace(ip netip.Addr, machine string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.actives.Load() >= MaxConnexions || s.parIP[ip] >= MaxConnexionsParIP || s.parMachine[machine] >= MaxConnexionsParEquipement {
		return false
	}
	s.parIP[ip]++
	s.parMachine[machine]++
	s.actives.Add(1)
	return true
}

func (s *Serveur) rendrePlace(ip netip.Addr, machine string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.parIP[ip]--; s.parIP[ip] <= 0 {
		delete(s.parIP, ip)
	}
	if s.parMachine[machine]--; s.parMachine[machine] <= 0 {
		delete(s.parMachine, machine)
	}
	s.actives.Add(-1)
}

// servir lit les messages d'une connexion (fermée après 5 min sans rien).
func (s *Serveur) servir(ctx context.Context, c *tls.Conn, machine string, ip netip.Addr) {
	defer c.Close()
	// Fermeture à l'arrêt du collecteur ; la surveillance s'arrête avec la
	// connexion (relecture du 21/11 : une goroutine restait par connexion
	// jusqu'au redémarrage, ~14 Kio chacune).
	arret := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer arret()
	_ = c.SetDeadline(time.Now().Add(DelaiPoigneeDeMain))
	if err := c.HandshakeContext(ctx); err != nil {
		s.refus[RefusTLS].Add(1)
		return
	}
	r := bufio.NewReaderSize(c, tailleTamponLecture)
	// tampon : message en cours, réutilisé (recevoir copie ce qu'il garde).
	var tampon []byte
	for {
		_ = c.SetReadDeadline(time.Now().Add(DelaiInactivite))
		trame, vides, err := lireTrameVides(r, tampon)
		tampon = trame[:0]
		if vides > 0 {
			s.compterVides(machine, ip, vides)
		}
		if err != nil {
			if errors.Is(err, ErrTrame) {
				s.refus[RefusTrame].Add(1)
			}
			return
		}
		if len(trame) > 0 {
			s.recevoir(machine, ip, trame)
		}
	}
}

// compterVides : n lignes vides reçues prennent chacune un jeton du débit
// de l'émetteur, comme un message (revue du 16/12, SPEC § 230.3). Ni
// envoyées ni comptées en refus : ce ne sont pas des messages.
func (s *Serveur) compterVides(machine string, ip netip.Addr, n int) {
	maintenant := s.opt.Maintenant()
	for range n {
		if !s.prendreDebit(machine, ip, maintenant) {
			return // seau vide : inutile d'insister
		}
	}
}

// prendreDebit : un jeton du débit de l'émetteur : celui de son adresse
// s'il est déclaré par une plage (un hôte bavard ne mange plus le débit des
// autres hôtes de la plage), puis celui de l'équipement.
func (s *Serveur) prendreDebit(machine string, ip netip.Addr, maintenant time.Time) bool {
	if s.plage(machine) && !s.prendreSource(ip, maintenant) {
		return false
	}
	return s.seau(machine).prendre(maintenant)
}

// recevoir : un message lu (débit, filterlog, format, heure). ip : adresse
// de l'émetteur (connexion TCP).
func (s *Serveur) recevoir(machine string, ip netip.Addr, trame []byte) {
	defer gardien.Rattraper("syslog") // un message mal lu : lui seul est perdu
	maintenant := s.opt.Maintenant()
	m, ok := Analyser(trame)
	if !ok {
		// Revue du 16/12, SPEC § 230.3 : une ligne refusée prend aussi un
		// jeton du débit (avant : gratuite, un flot de lignes illisibles
		// échappait à la limite). Au-delà du débit, comptée en « debit ».
		if !s.prendreDebit(machine, ip, maintenant) {
			s.refus[RefusDebit].Add(1)
			return
		}
		s.refus[RefusFormat].Add(1)
		return
	}
	// filterlog : débit propre à l'adresse IP vérifié AVANT le comptage
	// (revue du 28/11), seau séparé (un pare-feu bavard ne mange pas le
	// débit de ses autres journaux), puis ligne jetée sauf « Garder
	// filterlog » (elle prend alors aussi le débit de l'équipement).
	if m.App == "filterlog" {
		if !s.prendreFilterlog(ip, maintenant) {
			s.refus[RefusDebit].Add(1)
			return
		}
		if s.opt.Flux != nil {
			if f, ok := LireFilterlog(m.Texte); ok {
				s.opt.Flux.Ajouter(machine, f)
			}
		}
		if !s.opt.GarderFilterlog {
			s.refus[RefusFilterlog].Add(1)
			return
		}
	}
	// Plage : seau de l'adresse d'abord, puis celui de l'équipement.
	if !s.prendreDebit(machine, ip, maintenant) {
		s.refus[RefusDebit].Add(1)
		return
	}
	m.App = s.ident(machine, m.App, maintenant)
	heure := m.Heure
	// Heure annoncée gardée seulement si elle est plausible (RFC 5424 avec
	// fuseau) ; sinon heure de réception (RFC 3164 n'a ni année ni fuseau).
	if heure.IsZero() || heure.Year() == 0 || heure.Before(maintenant.Add(-ecartHeureMaxPasse)) || heure.After(maintenant.Add(ecartHeureMaxFutur)) {
		heure = maintenant
	}
	if !s.opt.Sortie(Ligne{Hote: machine, App: m.App, Niveau: m.Niveau, Texte: m.Texte, Heure: heure}) {
		s.refus[RefusFile].Add(1)
		return
	}
	s.mu.Lock()
	s.lignes[machine]++
	s.mu.Unlock()
}

// Etat : compteurs pour les métriques du collecteur.
type Etat struct {
	Lignes     map[string]uint64 // par équipement
	Refus      map[string]uint64 // par motif
	Connexions int64
}

// Etat renvoie une copie des compteurs.
func (s *Serveur) Etat() Etat {
	e := Etat{Lignes: map[string]uint64{}, Refus: map[string]uint64{}, Connexions: s.actives.Load()}
	s.mu.Lock()
	for k, v := range s.lignes {
		e.Lignes[k] = v
	}
	s.mu.Unlock()
	for k, v := range s.refus {
		e.Refus[k] = v.Load()
	}
	return e
}

// --- Débit par équipement (seau à jetons) ------------------------------------

// seau : seau à jetons commun (paquet debit) avec son verrou (partagé
// entre les connexions).
type seau struct {
	mu sync.Mutex
	b  debit.Seau
}

func nouveauSeau(debitS, rafale float64) *seau { return &seau{b: debit.Nouveau(debitS, rafale)} }

func (s *Serveur) seau(machine string) *seau {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.seaux[machine]
	if !ok {
		b = nouveauSeau(s.opt.Debit, s.opt.Rafale)
		s.seaux[machine] = b
	}
	return b
}

// prendreFilterlog : un jeton du seau filterlog de l'adresse ip. Trop
// d'adresses suivies (plus de maxSeauxIP, même après l'oubli des muettes) :
// refusé.
func (s *Serveur) prendreFilterlog(ip netip.Addr, maintenant time.Time) bool {
	return s.prendreParIP(s.seauxIP, ip, s.opt.Debit*multipleFilterlog, s.opt.Rafale*multipleFilterlog, maintenant)
}

// prendreSource : un jeton du seau de l'adresse ip d'un équipement déclaré
// par une plage (débit et rafale de l'équipement divisés par partIPPlage,
// un message par seconde et deux en rafale au moins).
func (s *Serveur) prendreSource(ip netip.Addr, maintenant time.Time) bool {
	return s.prendreParIP(s.seauxSource, ip, max(1, s.opt.Debit/partIPPlage), max(2, s.opt.Rafale/partIPPlage), maintenant)
}

// plage : équipement déclaré par une plage d'adresses ?
func (s *Serveur) plage(machine string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.plages[machine]
}

// prendreParIP : un jeton du seau de ip dans carte (créé au besoin). Carte
// bornée à maxSeauxIP adresses : les muettes depuis oubliSeauIP sont
// oubliées ; s'il en reste trop, refusé.
func (s *Serveur) prendreParIP(carte map[netip.Addr]*seau, ip netip.Addr, debit, rafale float64, maintenant time.Time) bool {
	s.mu.Lock()
	b, ok := carte[ip]
	if !ok {
		if len(carte) >= maxSeauxIP {
			for a, x := range carte {
				x.mu.Lock()
				muet := maintenant.Sub(x.b.Dernier()) > oubliSeauIP
				x.mu.Unlock()
				if muet { // seau plein de nouveau : l'oublier ne change rien
					delete(carte, a)
				}
			}
		}
		if len(carte) >= maxSeauxIP {
			s.mu.Unlock()
			return false
		}
		b = nouveauSeau(debit, rafale)
		carte[ip] = b
	}
	s.mu.Unlock()
	return b.prendre(maintenant)
}

// ident : nom de programme envoyé pour cet équipement. Les maxIdentsHeure
// premiers noms différents d'une heure passent ; au-delà, IdentAutre
// (mémoire bornée : équipements de la configuration × 50 noms de 48
// octets au plus).
func (s *Serveur) ident(machine, app string, maintenant time.Time) string {
	if app == "" {
		return app
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	h := s.idents[machine]
	if h == nil || maintenant.Sub(h.debut) >= time.Hour || maintenant.Before(h.debut) {
		h = &identsHeure{debut: maintenant, vus: map[string]struct{}{}}
		s.idents[machine] = h
	}
	if _, ok := h.vus[app]; ok {
		return app
	}
	if len(h.vus) >= maxIdentsHeure {
		return IdentAutre
	}
	h.vus[app] = struct{}{}
	return app
}

func (b *seau) prendre(maintenant time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Prendre(maintenant)
}
