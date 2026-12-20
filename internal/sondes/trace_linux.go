// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package sondes

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"syscall"
	"time"

	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
	"golang.org/x/sys/unix"
)

// famille : ce qui change entre IPv4 et IPv6.
type famille struct {
	domaine, proto        int
	niveau, optTTL, optRE int // setsockopt : durée de vie, erreurs remises
	origine               uint8
	echo                  icmp.Type
	reponse               icmp.Type
	delai, injoignable    uint8 // types ICMP « délai dépassé », « injoignable »
	protoICMP             int
}

var (
	famille4 = famille{unix.AF_INET, unix.IPPROTO_ICMP, unix.IPPROTO_IP, unix.IP_TTL, unix.IP_RECVERR,
		unix.SO_EE_ORIGIN_ICMP, ipv4.ICMPTypeEcho, ipv4.ICMPTypeEchoReply, 11, 3, 1}
	famille6 = famille{unix.AF_INET6, unix.IPPROTO_ICMPV6, unix.IPPROTO_IPV6, unix.IPV6_UNICAST_HOPS, unix.IPV6_RECVERR,
		unix.SO_EE_ORIGIN_ICMP6, ipv6.ICMPTypeEchoRequest, ipv6.ICMPTypeEchoReply, 3, 1, 58}
)

// tracerIP : un écho par saut, durée de vie 1, 2, 3…, jusqu'à la réponse
// de la cible, un « injoignable », SautsMax sauts ou muetsMax sauts muets.
func tracerIP(ctx context.Context, ip net.IP) ([]Saut, bool, error) {
	f := famille6
	var dest unix.Sockaddr
	if ip4 := ip.To4(); ip4 != nil {
		f = famille4
		dest = &unix.SockaddrInet4{Addr: [4]byte(ip4)}
	} else {
		dest = &unix.SockaddrInet6{Addr: [16]byte(ip.To16())}
	}
	fd, err := unix.Socket(f.domaine, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC|unix.SOCK_NONBLOCK, f.proto)
	if err != nil {
		if errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EPERM) {
			return nil, false, fmt.Errorf("%w : %w", ErrPingSansDroits, err)
		}
		return nil, false, fmt.Errorf("trace : ouverture du socket : %w", err)
	}
	defer unix.Close(fd)
	if err := unix.SetsockoptInt(fd, f.niveau, f.optRE, 1); err != nil {
		return nil, false, fmt.Errorf("trace : erreurs ICMP : %w", err)
	}
	var sauts []Saut
	muets := 0
	tampon, oob := make([]byte, 1500), make([]byte, 512)
	for ttl := 1; ttl <= SautsMax; ttl++ {
		if ctx.Err() != nil {
			return sauts, false, ctx.Err()
		}
		if err := unix.SetsockoptInt(fd, f.niveau, f.optTTL, ttl); err != nil {
			return sauts, false, err
		}
		msg := icmp.Message{Type: f.echo, Body: &icmp.Echo{Seq: ttl, Data: []byte("mirador")}}
		brut, err := msg.Marshal(nil)
		if err != nil {
			return sauts, false, err
		}
		envoi := time.Now()
		if err := unix.Sendto(fd, brut, 0, dest); err != nil {
			return sauts, false, fmt.Errorf("trace : envoi : %w", err)
		}
		s, fin := attendreSaut(ctx, fd, f, ip, ttl, envoi, tampon, oob)
		sauts = append(sauts, s)
		if fin != 0 {
			return sauts, fin == 1, nil
		}
		if s.Adresse == "" {
			if muets++; muets >= muetsMax {
				return sauts, false, nil
			}
		} else {
			muets = 0
		}
	}
	return sauts, false, nil
}

// attendreSaut : réponse à l'écho numéro ttl (attenteSaut au plus).
// fin : 0 continuer, 1 cible atteinte, 2 injoignable (arrêt).
func attendreSaut(ctx context.Context, fd int, f famille, cible net.IP, ttl int, envoi time.Time, tampon, oob []byte) (Saut, int) {
	s := Saut{Num: ttl}
	limite := envoi.Add(attenteSaut)
	if d, ok := ctx.Deadline(); ok && d.Before(limite) {
		limite = d
	}
	for {
		reste := time.Until(limite)
		if reste <= 0 {
			return s, 0
		}
		pfd := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN | unix.POLLERR}} // #nosec G115 -- descripteur
		n, err := unix.Poll(pfd, int(min(reste, 200*time.Millisecond)/time.Millisecond)+1)
		if err != nil && !errors.Is(err, unix.EINTR) {
			return s, 0
		}
		if ctx.Err() != nil {
			return s, 0
		}
		if n == 0 {
			continue
		}
		// Erreur remise par le noyau : un routeur a répondu.
		if pfd[0].Revents&unix.POLLERR != 0 {
			lu, loob, _, _, err := unix.Recvmsg(fd, tampon, oob, unix.MSG_ERRQUEUE)
			if err == nil {
				if adr, typ, ok := lireErreurICMP(f, oob[:loob]); ok && seqEcho(tampon[:lu]) == ttl {
					s.Adresse, s.Duree = adr.String(), time.Since(envoi)
					switch {
					case typ == f.delai:
						return s, 0
					case typ == f.injoignable:
						if adr.Equal(cible) {
							return s, 1 // la cible elle-même : elle est là
						}
						return s, 2
					}
				}
			}
			continue
		}
		// Réponse à l'écho : la cible est atteinte.
		if pfd[0].Revents&unix.POLLIN != 0 {
			lu, de, err := unix.Recvfrom(fd, tampon, 0)
			if err != nil {
				continue
			}
			rep, err := icmp.ParseMessage(f.protoICMP, tampon[:lu])
			if err != nil || rep.Type != f.reponse {
				continue
			}
			if e, ok := rep.Body.(*icmp.Echo); !ok || e.Seq != ttl {
				continue // réponse à un saut précédent, arrivée en retard
			}
			s.Adresse, s.Duree = adresseDe(de).String(), time.Since(envoi)
			return s, 1
		}
	}
}

// lireErreurICMP : routeur fautif et type ICMP d'une erreur remise
// (struct sock_extended_err, suivie de l'adresse du routeur).
func lireErreurICMP(f famille, oob []byte) (net.IP, uint8, bool) {
	msgs, err := unix.ParseSocketControlMessage(oob)
	if err != nil {
		return nil, 0, false
	}
	for _, m := range msgs {
		if int(m.Header.Level) != f.niveau || int(m.Header.Type) != f.optRE {
			continue
		}
		return decoderErreur(f, m.Data)
	}
	return nil, 0, false
}

// decoderErreur : séparé pour les tests (données construites à la main).
func decoderErreur(f famille, d []byte) (net.IP, uint8, bool) {
	const taille = 16 // sizeof(struct sock_extended_err)
	if len(d) < taille || d[4] != f.origine {
		return nil, 0, false
	}
	typ := d[5]
	adr := d[taille:]
	switch f.domaine {
	case unix.AF_INET:
		// sockaddr_in : famille (2), port (2), adresse (4).
		if len(adr) < 8 || binary.NativeEndian.Uint16(adr) != unix.AF_INET {
			return nil, 0, false
		}
		return net.IP(append([]byte(nil), adr[4:8]...)), typ, true
	default:
		// sockaddr_in6 : famille (2), port (2), flux (4), adresse (16).
		if len(adr) < 24 || binary.NativeEndian.Uint16(adr) != unix.AF_INET6 {
			return nil, 0, false
		}
		return net.IP(append([]byte(nil), adr[8:24]...)), typ, true
	}
}

// seqEcho : numéro de l'écho renvoyé avec l'erreur (en-tête ICMP de notre
// écho : type, code, somme, identifiant, numéro) ; -1 si illisible.
func seqEcho(b []byte) int {
	if len(b) < 8 {
		return -1
	}
	return int(binary.BigEndian.Uint16(b[6:8]))
}

func adresseDe(sa unix.Sockaddr) net.IP {
	switch a := sa.(type) {
	case *unix.SockaddrInet4:
		return net.IP(a.Addr[:])
	case *unix.SockaddrInet6:
		return net.IP(a.Addr[:])
	}
	return nil
}
