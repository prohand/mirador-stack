// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package dhcpvu

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"sync"
	"syscall"
	"time"
)

// chercheur : ports et délais, changés dans les tests.
type chercheur struct {
	client, serveur int
	vers            netip.Addr
	delai           time.Duration // écoute, par interface
	relance         time.Duration // 2e demande (la 1re peut se perdre)
}

// Certains serveurs vérifient par un ping que l'adresse est libre avant de
// répondre (1 à 3 s) : 8 s d'écoute.
func enService() chercheur {
	return chercheur{client: 68, serveur: 67, vers: netip.AddrFrom4([4]byte{255, 255, 255, 255}), delai: 8 * time.Second, relance: 3 * time.Second}
}

// Chercher : une recherche sur toutes les interfaces, en même temps.
func Chercher(ctx context.Context) (*Fichier, error) {
	l, err := interfaces()
	if err != nil {
		return nil, err
	}
	return enService().chercher(ctx, l), nil
}

func (c chercheur) chercher(ctx context.Context, l []net.Interface) *Fichier {
	f := &Fichier{V: version, Interfaces: []string{}, Serveurs: []Serveur{}}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, i := range l {
		f.Interfaces = append(f.Interfaces, i.Name)
		wg.Go(func() {
			s, err := c.surInterface(ctx, i)
			mu.Lock()
			defer mu.Unlock()
			f.Serveurs = append(f.Serveurs, s...)
			if err != nil {
				f.Echecs = append(f.Echecs, Echec{Interface: i.Name, Motif: motif(err)})
			}
		})
	}
	wg.Wait()
	f.Serveurs = f.Serveurs[:min(len(f.Serveurs), maxServeurs)]
	f.T = time.Now().Unix()
	return f
}

func motif(err error) string {
	switch {
	case errors.Is(err, syscall.EADDRINUSE):
		return MotifPort
	case errors.Is(err, syscall.EPERM), errors.Is(err, syscall.EACCES):
		return MotifDroit
	}
	return MotifAutre
}

func (c chercheur) surInterface(ctx context.Context, i net.Interface) ([]Serveur, error) {
	ecoute := net.ListenConfig{Control: func(_, _ string, rc syscall.RawConn) error {
		var err error
		if e := rc.Control(func(fd uintptr) {
			// REUSEADDR : le client DHCP de la machine tient souvent déjà
			// le port 68 ; une diffusion arrive aux deux.
			s := int(fd) // #nosec G115 -- numéro de fichier ouvert
			err = errors.Join(syscall.SetsockoptInt(s, syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1),
				syscall.SetsockoptInt(s, syscall.SOL_SOCKET, syscall.SO_BROADCAST, 1),
				syscall.BindToDevice(s, i.Name))
		}); e != nil {
			return e
		}
		return err
	}}
	// #nosec G102 -- limité à une seule carte par BindToDevice (ci-dessus) ; une diffusion n'a pas d'adresse à elle
	pc, err := ecoute.ListenPacket(ctx, "udp4", ":"+strconv.Itoa(c.client))
	if err != nil {
		return nil, err
	}
	conn := pc.(*net.UDPConn)
	defer func() { _ = conn.Close() }()

	var alea [4]byte
	if _, err := rand.Read(alea[:]); err != nil {
		return nil, err
	}
	xid := binary.BigEndian.Uint32(alea[:])
	paquet, vers := demande(xid, i.HardwareAddr), netip.AddrPortFrom(c.vers, uint16(c.serveur)) // #nosec G115 -- port constant
	if _, err := conn.WriteToUDPAddrPort(paquet, vers); err != nil {
		return nil, err
	}
	fin := time.Now().Add(c.delai)
	relance := time.Now().Add(c.relance)
	relancee := false
	var out []Serveur
	tampon := make([]byte, 1500)
	// Au plus 1000 paquets lus : un réseau bavard ne retient pas le service.
	for lus := 0; lus < 1000 && ctx.Err() == nil; {
		echeance := fin
		if !relancee {
			echeance = relance
		}
		_ = conn.SetReadDeadline(echeance)
		n, de, err := conn.ReadFromUDPAddrPort(tampon)
		if err != nil {
			var ne net.Error
			if !errors.As(err, &ne) || !ne.Timeout() {
				return out, err
			}
			if relancee {
				break
			}
			relancee = true
			_, _ = conn.WriteToUDPAddrPort(paquet, vers)
			continue
		}
		lus++
		s, ok := offre(tampon[:n], xid, i.HardwareAddr, de.Addr().Unmap())
		s.Interface = i.Name
		if ok && !slices.Contains(out, s) && len(out) < maxServeurs {
			out = append(out, s)
		}
	}
	return out, nil
}
