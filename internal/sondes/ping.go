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

// essaiPing : un écho ICMP vers une cible (nom ou adresse), après le
// contrôle de l'adresse résolue (Options.Refuser).
func essaiPing(ctx context.Context, cible string, o Options) error {
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, cible)
	if err != nil {
		return err
	}
	if len(ips) == 0 {
		return errors.New("nom sans adresse")
	}
	ip := ips[0].IP
	if o.Refuser != nil && o.Refuser(ip) {
		return fmt.Errorf("adresse %s %s", ip, refus)
	}
	return PingAdresse(ctx, ip)
}

// ErrPingSansDroits : le socket « ping » sans droits est refusé par le
// noyau (réglage net.ipv4.ping_group_range) : aucun ping n'est possible.
var ErrPingSansDroits = errors.New("ping impossible sans droits (réglage net.ipv4.ping_group_range)")

// PingAdresse : un écho ICMP vers une adresse, par le socket « ping » sans
// droits de Linux (SOCK_DGRAM, autorisé par net.ipv4.ping_group_range,
// ouvert à tous par défaut sur Debian 12 et Ubuntu). Rien d'autre n'est
// envoyé. Attente : jusqu'à l'échéance de ctx (Delai s'il n'en a pas).
// Seule une réponse de l'adresse pinguée compte. Aucun contrôle d'adresse
// ici : il est fait avant (essaiPing, scan ping de l'IPAM).
func PingAdresse(ctx context.Context, ip net.IP) error {
	reseau, ecoute, proto := "udp4", "0.0.0.0", 1
	var typ icmp.Type = ipv4.ICMPTypeEcho
	if ip.To4() == nil {
		reseau, ecoute, proto, typ = "udp6", "::", 58, ipv6.ICMPTypeEchoRequest
	}
	c, err := icmp.ListenPacket(reseau, ecoute)
	if err != nil {
		// Revue du 16/12, SPEC § 230.3 : « sans droits » seulement pour un
		// vrai refus du noyau (EACCES, EPERM). Un manque passager (trop de
		// fichiers ouverts, mémoire) n'arrête plus le scan ping de l'IPAM
		// avec un message faux sur les droits.
		if errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EPERM) {
			return fmt.Errorf("%w : %w", ErrPingSansDroits, err)
		}
		return fmt.Errorf("ping : ouverture du socket : %w", err)
	}
	defer c.Close()
	fin, ok := ctx.Deadline()
	if !ok {
		fin = time.Now().Add(Delai)
	}
	_ = c.SetDeadline(fin)
	msg := icmp.Message{Type: typ, Body: &icmp.Echo{ID: os.Getpid() & 0xffff, Seq: 1, Data: []byte("mirador")}}
	brut, err := msg.Marshal(nil)
	if err != nil {
		return err
	}
	if _, err := c.WriteTo(brut, &net.UDPAddr{IP: ip}); err != nil {
		return err
	}
	tampon := make([]byte, 1500)
	for {
		n, de, err := c.ReadFrom(tampon)
		if err != nil {
			return err
		}
		// Réponse d'une autre adresse (le noyau ne remet à ce socket que
		// les échos de son identifiant, mais une machine peut répondre à
		// la place d'une autre) : ignorée.
		if u, ok := de.(*net.UDPAddr); ok && !u.IP.Equal(ip) {
			continue
		}
		rep, err := icmp.ParseMessage(proto, tampon[:n])
		if err != nil {
			continue
		}
		if rep.Type == ipv4.ICMPTypeEchoReply || rep.Type == ipv6.ICMPTypeEchoReply {
			return nil
		}
	}
}
