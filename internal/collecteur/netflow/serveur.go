// SPDX-License-Identifier: GPL-3.0-or-later

package netflow

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/protocole"
)

// Écoute UDP du NetFlow (SPEC § 146) : adresse privée du LAN seulement,
// paquets des seuls exportateurs listés, débit borné par exportateur,
// taille de paquet bornée.

// Limites.
const (
	// MaxPaquet : taille d'un paquet accepté (OPNsense envoie des paquets
	// de moins de 1 500 octets ; 8 Kio laisse de la place aux trames géantes).
	MaxPaquet = 8 << 10
	// DebitDefaut, RafaleDefaut : paquets par seconde et par exportateur.
	// Un paquet v9 porte une vingtaine de flux : 500 paquets/s ≈ 10 000
	// flux/s, bien au-delà d'un réseau domestique ou de PME.
	DebitDefaut  = 500
	RafaleDefaut = 1000
	// tamponNoyau : file de réception demandée au noyau (rafales).
	tamponNoyau = 256 << 10
	// cloture : vérification de la fin de minute (résumé envoyé au plus
	// cloture après la fin de la minute, même sans nouveau paquet).
	cloture = 2 * time.Second
)

// Motifs de refus d'un paquet (mesure mirador_collecteur_netflow_refus_total).
const (
	RefusSource   = "source_inconnue"
	RefusTaille   = "taille"
	RefusDebit    = "debit"
	RefusVersion  = "version"
	RefusMalforme = "malforme"
)

// Motifs : tous les motifs de refus (ordre d'affichage).
var Motifs = []string{RefusSource, RefusTaille, RefusDebit, RefusVersion, RefusMalforme}

// Règle d'adresse d'écoute (remplaçable dans les tests seulement : écoute
// en 127.0.0.1). La même que pour le syslog du collecteur.
var adresseAutorisee = config.AdressePrivee

// Options du serveur NetFlow.
type Options struct {
	Ecoute       string
	Exportateurs []config.Exportateur
	// Debit, Rafale : paquets/s par exportateur (0 : défauts).
	Debit, Rafale float64
	// Sortie reçoit chaque résumé d'une minute close (jamais bloquante).
	Sortie     func(protocole.TraficResume)
	Journal    *slog.Logger
	Maintenant func() time.Time
	// Max : entrées suivies par minute (0 : MaxEntrees).
	Max int
}

// exportateur : un pare-feu accepté, son décodeur et son débit.
type exportateur struct {
	nom     string
	dec     *Decodeur
	seau    seau
	paquets atomic.Uint64
	flux    atomic.Uint64
	modeles atomic.Int64
}

// Serveur : écoute NetFlow.
type Serveur struct {
	opt          Options
	exportateurs map[netip.Addr]*exportateur
	agregat      Agregat
	refus        [5]atomic.Uint64
	sansModele   atomic.Uint64
	ouverte      atomic.Bool
	ecoute       net.Addr
	pret         chan struct{}
	pretUnef     sync.Once
}

// Nouveau prépare le serveur (adresse et exportateurs vérifiés).
func Nouveau(opt Options) (*Serveur, error) {
	if opt.Maintenant == nil {
		opt.Maintenant = time.Now
	}
	if opt.Debit <= 0 {
		opt.Debit = DebitDefaut
	}
	if opt.Rafale <= 0 {
		opt.Rafale = RafaleDefaut
	}
	if opt.Sortie == nil {
		opt.Sortie = func(protocole.TraficResume) {}
	}
	hote, _, err := net.SplitHostPort(opt.Ecoute)
	if err != nil {
		return nil, err
	}
	a, err := netip.ParseAddr(hote)
	if err != nil || !adresseAutorisee(a) {
		// Défense en profondeur (déjà vérifié dans la configuration) : jamais
		// d'écoute sur une adresse publique ni sur toutes les adresses.
		return nil, fmt.Errorf("netflow : écoute refusée sur %q (adresse privée du LAN seulement)", opt.Ecoute)
	}
	s := &Serveur{opt: opt, exportateurs: map[netip.Addr]*exportateur{}, pret: make(chan struct{})}
	s.agregat.Max = opt.Max
	for _, e := range opt.Exportateurs {
		ip, err := netip.ParseAddr(e.Adresse)
		if err != nil {
			return nil, fmt.Errorf("netflow : exportateur %q invalide", e.Adresse)
		}
		s.exportateurs[ip.Unmap()] = &exportateur{nom: e.Machine, dec: NouveauDecodeur(),
			seau: seau{jetons: opt.Rafale, debit: opt.Debit, rafale: opt.Rafale}}
	}
	return s, nil
}

// Pret : fermé quand l'écoute est ouverte (tests).
func (s *Serveur) Pret() <-chan struct{} { return s.pret }

// Adresse : adresse réellement écoutée (tests : port 0).
func (s *Serveur) Adresse() net.Addr { return s.ecoute }

// Ouverte : l'écoute est ouverte en ce moment.
func (s *Serveur) Ouverte() bool { return s.ouverte.Load() }

// ErrPortRefuse : le noyau refuse l'écoute (règle SocketBindDeny du
// service systemd d'avant le NetFlow).
var ErrPortRefuse = errors.New("port UDP refusé par le service systemd : relancer le script d'installation du collecteur (il autorise le port 2055)")

// Tourner écoute jusqu'à l'arrêt du contexte.
func (s *Serveur) Tourner(ctx context.Context) error {
	var lc net.ListenConfig
	pc, err := lc.ListenPacket(ctx, "udp", s.opt.Ecoute)
	if err != nil {
		if errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EACCES) {
			return fmt.Errorf("netflow : écoute impossible sur %s : %w", s.opt.Ecoute, ErrPortRefuse)
		}
		return fmt.Errorf("netflow : écoute impossible sur %s : %w", s.opt.Ecoute, err)
	}
	conn := pc.(*net.UDPConn)
	_ = conn.SetReadBuffer(tamponNoyau)
	s.ecoute = conn.LocalAddr()
	s.ouverte.Store(true)
	defer s.ouverte.Store(false)
	s.pretUnef.Do(func() { close(s.pret) })
	if s.opt.Journal != nil {
		s.opt.Journal.Info("netflow : écoute ouverte", "adresse", s.ecoute.String(), "exportateurs", len(s.exportateurs))
	}
	// Fin de minute : résumé envoyé même si plus rien n'arrive.
	fini := make(chan struct{})
	defer close(fini)
	go func() {
		t := time.NewTicker(cloture)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				_ = conn.Close()
				return
			case <-fini:
				return
			case <-t.C:
				s.sortir(s.agregat.Clore(s.opt.Maintenant()))
			}
		}
	}()
	tampon := make([]byte, MaxPaquet+1) // un octet de plus : paquet trop grand repéré
	var flux []Flux
	for {
		n, src, err := conn.ReadFromUDPAddrPort(tampon)
		if err != nil {
			if ctx.Err() != nil {
				// Minute en cours : perdue à l'arrêt (au plus une minute). L'envoyer
				// à moitié ferait deux résumés pour la même minute après la relance.
				return nil
			}
			if errors.Is(err, net.ErrClosed) {
				return err
			}
			time.Sleep(100 * time.Millisecond) // erreur passagère
			continue
		}
		flux = s.recevoir(src.Addr().Unmap(), tampon[:n], flux[:0])
	}
}

// recevoir : un paquet reçu de ip (source, taille, débit, décodage, puis
// agrégation). flux : tampon réutilisé, rendu pour le paquet suivant.
func (s *Serveur) recevoir(ip netip.Addr, p []byte, flux []Flux) []Flux {
	e := s.exportateurs[ip]
	if e == nil {
		// Source inconnue : rien d'autre n'est fait (pas même le décodage).
		s.refus[0].Add(1)
		return flux
	}
	if len(p) > MaxPaquet {
		s.refus[1].Add(1)
		return flux
	}
	maintenant := s.opt.Maintenant()
	if !e.seau.prendre(maintenant) {
		s.refus[2].Add(1)
		return flux
	}
	flux, b, err := e.dec.Lire(p, maintenant, flux)
	e.modeles.Store(int64(e.dec.Modeles()))
	s.sansModele.Add(uint64(b.SansModele)) // #nosec G115 -- compteur de blocs du paquet, jamais négatif
	if b.Incomplets > 0 {
		s.agregat.Ignores[indiceIgnore(IgnoreIncomplet)].Add(uint64(b.Incomplets))
	}
	switch {
	case errors.Is(err, ErrVersion):
		s.refus[3].Add(1)
		return flux
	case err != nil:
		s.refus[4].Add(1)
		return flux
	}
	e.paquets.Add(1)
	e.flux.Add(uint64(len(flux)))
	s.sortir(s.agregat.Ajouter(e.nom, flux, maintenant))
	return flux
}

func (s *Serveur) sortir(rs []protocole.TraficResume) {
	for _, r := range rs {
		s.opt.Sortie(r)
	}
}

// Etat : compteurs pour les mesures du collecteur.
type Etat struct {
	Paquets       map[string]uint64 // acceptés, par équipement
	Flux          map[string]uint64 // décodés, par équipement
	Refus         map[string]uint64 // paquets refusés, par motif
	Ignores       map[string]uint64 // flux ignorés, par motif
	Comptes       uint64            // flux comptés dans les résumés
	SansModele    uint64            // blocs v9 reçus avant leur modèle
	LignesPerdues uint64            // lignes au-delà des 50 par genre
	Suivies       int64             // entrées de la dernière minute close
	Modeles       int64             // modèles v9 connus
}

// Etat renvoie une copie des compteurs.
func (s *Serveur) Etat() Etat {
	e := Etat{Paquets: map[string]uint64{}, Flux: map[string]uint64{}, Refus: map[string]uint64{}, Ignores: map[string]uint64{},
		Comptes: s.agregat.Comptes.Load(), SansModele: s.sansModele.Load(), LignesPerdues: s.agregat.LignesPerdues.Load(),
		Suivies: s.agregat.Suivies.Load()}
	for _, x := range s.exportateurs {
		e.Paquets[x.nom] += x.paquets.Load()
		e.Flux[x.nom] += x.flux.Load()
		e.Modeles += x.modeles.Load()
	}
	for i, m := range Motifs {
		e.Refus[m] = s.refus[i].Load()
	}
	for i, m := range MotifsIgnores {
		e.Ignores[m] = s.agregat.Ignores[i].Load()
	}
	return e
}

// --- Débit par exportateur (seau à jetons, comme le syslog) -----------------

type seau struct {
	jetons        float64
	debit, rafale float64
	dernier       time.Time
}

// prendre : un jeton (une seule goroutine : la boucle de lecture).
func (b *seau) prendre(maintenant time.Time) bool {
	if !b.dernier.IsZero() {
		b.jetons = min(b.rafale, b.jetons+maintenant.Sub(b.dernier).Seconds()*b.debit)
	}
	b.dernier = maintenant
	if b.jetons < 1 {
		return false
	}
	b.jetons--
	return true
}
