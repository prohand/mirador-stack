// SPDX-License-Identifier: GPL-3.0-or-later

package sondes

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"syscall"
	"time"

	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
)

// Ping d'une sonde (retour du 19/12, SPEC § 244) : trois échos par essai au
// lieu d'un. Un paquet perdu ne compte plus comme une panne dans la dispo
// 24 h ; la perte est relevée (mirador_sonde_perte_ratio). Temps de réponse
// de la sonde : moyenne des allers-retours reçus (comme « ping »), et non
// la durée de tout l'essai (qui compte les 200 ms entre deux échos).
const (
	PingsParEssai = 3
	ecartPings    = 200 * time.Millisecond
	// attenteReste : une fois tous les échos partis et au moins une
	// réponse reçue, attente des réponses manquantes (paquets perdus).
	attenteReste = time.Second
)

// MesurePing : résultat d'une série d'échos.
type MesurePing struct {
	Envoyes, Recus int
	Moyenne        time.Duration // aller-retour moyen des réponses reçues
}

// Perte : part des échos sans réponse (0 à 1).
func (m MesurePing) Perte() float64 {
	if m.Envoyes == 0 {
		return 0
	}
	return 1 - float64(m.Recus)/float64(m.Envoyes)
}

// essaiPing : échos ICMP vers une cible (nom ou adresse), après le contrôle
// de l'adresse résolue (Options.Refuser).
//
// Nom avec une adresse IPv4 et une IPv6 (retour du 19/12) : avant, seule la
// première adresse rendue par le résolveur était essayée, souvent l'IPv6 ;
// sur un LAN sans IPv6 routée, la sonde était en échec alors que la machine
// répondait en IPv4. Maintenant : une adresse de chaque famille au plus,
// dans l'ordre du résolveur ; la seconde est essayée si la première ne
// répond pas (chacune a sa part du délai de l'essai).
func essaiPing(ctx context.Context, cible string, o Options) (MesurePing, error) {
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, cible)
	if err != nil {
		return MesurePing{}, err
	}
	candidats := adressesPing(ips)
	if len(candidats) == 0 {
		return MesurePing{}, errors.New("nom sans adresse")
	}
	var derniere error
	for i, ip := range candidats {
		if o.Refuser != nil && o.Refuser(ip) {
			derniere = fmt.Errorf("adresse %s %s", ip, refus)
			continue
		}
		sous, fin := ctx, func() {}
		if reste := len(candidats) - i; reste > 1 {
			if echeance, ok := ctx.Deadline(); ok {
				sous, fin = context.WithTimeout(ctx, time.Until(echeance)/time.Duration(reste))
			}
		}
		m, err := pingSerie(sous, ip, PingsParEssai)
		fin()
		if err == nil {
			return m, nil
		}
		derniere = err
		if errors.Is(err, ErrPingSansDroits) || ctx.Err() != nil {
			break
		}
	}
	return MesurePing{}, derniere
}

// adressesPing : première adresse de chaque famille, dans l'ordre du résolveur.
func adressesPing(ips []net.IPAddr) []net.IP {
	var out []net.IP
	vu4, vu6 := false, false
	for _, a := range ips {
		switch {
		case a.IP.To4() != nil && !vu4:
			vu4 = true
			out = append(out, a.IP)
		case a.IP.To4() == nil && !vu6:
			vu6 = true
			out = append(out, a.IP)
		}
	}
	return out
}

// ErrPingSansDroits : le socket « ping » sans droits est refusé par le
// noyau (réglage net.ipv4.ping_group_range) : aucun ping n'est possible.
var ErrPingSansDroits = errors.New("ping impossible sans droits (réglage net.ipv4.ping_group_range)")

// PingAdresse : un écho ICMP vers une adresse (scan ping de l'IPAM). Voir
// pingSerie. Aucun contrôle d'adresse ici : il est fait avant (essaiPing,
// scan ping de l'IPAM).
func PingAdresse(ctx context.Context, ip net.IP) error {
	_, err := pingSerie(ctx, ip, 1)
	return err
}

// pingSerie : n échos ICMP vers une adresse, 200 ms d'écart, par le socket
// « ping » sans droits de Linux (SOCK_DGRAM, autorisé par
// net.ipv4.ping_group_range, ouvert à tous par défaut sur Debian 12 et
// Ubuntu). Rien d'autre n'est envoyé. Attente : jusqu'à l'échéance de ctx
// (Delai s'il n'en a pas), ou une seconde après le dernier écho si une
// réponse est déjà là. Seules les réponses de l'adresse pinguée, à un de
// nos numéros d'écho, comptent. Erreur : aucune réponse.
func pingSerie(ctx context.Context, ip net.IP, n int) (MesurePing, error) {
	reseau, ecoute, proto := "udp4", "0.0.0.0", 1
	var typ icmp.Type = ipv4.ICMPTypeEcho
	if ip.To4() == nil {
		reseau, ecoute, proto, typ = "udp6", "::", 58, ipv6.ICMPTypeEchoRequest
	}
	m := MesurePing{}
	c, err := icmp.ListenPacket(reseau, ecoute)
	if err != nil {
		// Revue du 16/12, SPEC § 230.3 : « sans droits » seulement pour un
		// vrai refus du noyau (EACCES, EPERM). Un manque passager (trop de
		// fichiers ouverts, mémoire) n'arrête plus le scan ping de l'IPAM
		// avec un message faux sur les droits.
		if errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EPERM) {
			return m, fmt.Errorf("%w : %w", ErrPingSansDroits, err)
		}
		return m, fmt.Errorf("ping : ouverture du socket : %w", err)
	}
	defer c.Close()
	fin, ok := ctx.Deadline()
	if !ok {
		fin = time.Now().Add(Delai)
	}
	envoi := make([]time.Time, n+1) // par numéro d'écho (1 à n)
	recu := make([]bool, n+1)
	envoyer := func(seq int) error {
		msg := icmp.Message{Type: typ, Body: &icmp.Echo{ID: os.Getpid() & 0xffff, Seq: seq, Data: []byte("mirador")}}
		brut, err := msg.Marshal(nil)
		if err != nil {
			return err
		}
		envoi[seq] = time.Now()
		_, err = c.WriteTo(brut, &net.UDPAddr{IP: ip})
		return err
	}
	if err := envoyer(1); err != nil {
		return m, err
	}
	m.Envoyes = 1
	var somme time.Duration
	tampon := make([]byte, 1500)
	for m.Recus < n {
		// Échéance de lecture : prochain écho à envoyer, ou fin de l'attente.
		limite := fin
		if m.Envoyes < n {
			limite = minTemps(limite, envoi[m.Envoyes].Add(ecartPings))
		} else if m.Recus > 0 {
			limite = minTemps(limite, envoi[n].Add(attenteReste))
		}
		_ = c.SetReadDeadline(limite)
		lu, de, err := c.ReadFrom(tampon)
		if err != nil {
			var ne net.Error
			if !errors.As(err, &ne) || !ne.Timeout() {
				if m.Recus > 0 {
					break // la machine a déjà répondu : pas un échec
				}
				return m, err
			}
			if limite.Before(fin) && m.Envoyes < n {
				// Écho parti ou non, il compte comme envoyé ; un refus du
				// noyau alors que la machine a déjà répondu est une perte,
				// pas une panne (SPEC § 274).
				if err := envoyer(m.Envoyes + 1); err != nil && m.Recus == 0 {
					return m, err
				}
				m.Envoyes++
				continue
			}
			if m.Recus > 0 {
				break // réponses manquantes : perdues
			}
			return m, err // aucune réponse dans le délai
		}
		// Réponse d'une autre adresse (le noyau ne remet à ce socket que
		// les échos de son identifiant, mais une machine peut répondre à
		// la place d'une autre) : ignorée.
		if u, ok := de.(*net.UDPAddr); ok && !u.IP.Equal(ip) {
			continue
		}
		rep, err := icmp.ParseMessage(proto, tampon[:lu])
		if err != nil || (rep.Type != ipv4.ICMPTypeEchoReply && rep.Type != ipv6.ICMPTypeEchoReply) {
			continue
		}
		e, ok := rep.Body.(*icmp.Echo)
		if !ok || e.Seq < 1 || e.Seq > m.Envoyes || recu[e.Seq] {
			continue // écho d'un autre numéro, ou en double
		}
		recu[e.Seq] = true
		m.Recus++
		somme += time.Since(envoi[e.Seq])
	}
	m.Moyenne = somme / time.Duration(m.Recus)
	return m, nil
}

func minTemps(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}
