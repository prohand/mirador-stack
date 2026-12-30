// SPDX-License-Identifier: GPL-3.0-or-later

package dnspublic

import (
	"context"
	"encoding/hex"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"mirador-stack/internal/gardien"
)

// ListeNoire : liste publique interrogée par le DNS (RFC 5782), utilisée par
// les serveurs de messagerie pour refuser les mails d'une adresse.
type ListeNoire struct {
	Nom, Zone string
	Retrait   string // où demander le retrait
	IPv6      bool
}

// ListesNoires : gratuites pour un petit usage, sans compte.
var ListesNoires = []ListeNoire{
	{"Spamhaus", "zen.spamhaus.org", "https://check.spamhaus.org/", true},
	{"SpamCop", "bl.spamcop.net", "https://www.spamcop.net/bl.shtml", false},
	{"PSBL", "psbl.surriel.com", "https://psbl.org/", false},
	{"Mailspike", "bl.mailspike.net", "https://mailspike.io/ip_verify", false},
	{"DroneBL", "dnsbl.dronebl.org", "https://dronebl.org/lookup", false},
	{"UCEPROTECT", "dnsbl-1.uceprotect.net", "https://www.uceprotect.net/en/rblcheck.php", false},
}

// Adresse : listes où elle se trouve.
type Adresse struct {
	Listes []Presence `json:"listes,omitempty"`
}

// Presence : une liste, et ce que sa réponse veut dire.
type Presence struct {
	Nom  string `json:"nom"`
	Sens string `json:"sens,omitempty"`
	Vu   int64  `json:"vu,omitempty"` // dernière fois que la liste l'a dit
}

// Retrait : adresse web pour demander le retrait.
func (p Presence) Retrait() string {
	for _, l := range ListesNoires {
		if l.Nom == p.Nom {
			return l.Retrait
		}
	}
	return ""
}

// Noms : pour l'alerte.
func (a Adresse) Noms() string {
	var l []string
	for _, p := range a.Listes {
		l = append(l, p.Nom)
	}
	return strings.Join(l, ", ")
}

// listesNoires : une liste qui ne répond pas garde le résultat d'avant, une
// semaine au plus (liste fermée : l'alerte ne finirait jamais).
func (s *Suivi) listesNoires(ctx context.Context, adresses []string, avant map[string]Adresse, t time.Time) (map[string]Adresse, []string) {
	out := map[string]Adresse{}
	for _, a := range adresses {
		out[a] = Adresse{}
	}
	if len(adresses) == 0 {
		return out, nil
	}
	var muettes []string
	garder := func(l ListeNoire, a string) {
		for _, p := range avant[a].Listes {
			if p.Nom == l.Nom && t.Sub(time.Unix(p.Vu, 0)) < gardeReponse {
				x := out[a]
				x.Listes = append(x.Listes, p)
				out[a] = x
			}
		}
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, l := range ListesNoires {
		wg.Go(func() {
			defer gardien.Rattraper("DNS public")
			ok := s.enService(ctx, l)
			for _, a := range adresses {
				ip, err := netip.ParseAddr(a)
				if err != nil || ip.Is6() && !l.IPv6 {
					continue
				}
				var p Presence
				trouve := false
				if ok {
					var codes []string
					if codes, ok = s.demander(ctx, l, ip); ok {
						p, trouve = lireCodes(l, codes)
					}
				}
				mu.Lock()
				if !ok {
					garder(l, a)
				} else if trouve {
					x := out[a]
					p.Vu = t.Unix()
					x.Listes = append(x.Listes, p)
					out[a] = x
				}
				mu.Unlock()
			}
			if !ok {
				mu.Lock()
				muettes = append(muettes, l.Nom)
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	for _, x := range out {
		slices.SortFunc(x.Listes, func(a, b Presence) int { return strings.Compare(a.Nom, b.Nom) })
	}
	slices.Sort(muettes)
	return out, muettes
}

// enService : une liste contient toujours 127.0.0.2 et jamais 127.0.0.1
// (RFC 5782 § 5). Une liste abandonnée répond parfois « oui » à tout ;
// Spamhaus refuse les grands serveurs DNS publics.
func (s *Suivi) enService(ctx context.Context, l ListeNoire) bool {
	oui, ok := s.demander(ctx, l, netip.MustParseAddr("127.0.0.2"))
	if !ok || !slices.ContainsFunc(oui, func(c string) bool { return strings.HasPrefix(c, "127.0.") }) {
		return false
	}
	non, ok := s.demander(ctx, l, netip.MustParseAddr("127.0.0.1"))
	return ok && len(non) == 0
}

// demander : codes renvoyés ; aucun : pas sur la liste. ok faux : pas de
// réponse valable.
func (s *Suivi) demander(ctx context.Context, l ListeNoire, a netip.Addr) (codes []string, ok bool) {
	ctx, fin := context.WithTimeout(ctx, delaiDNS)
	defer fin()
	codes, err := s.DNS.LookupHost(ctx, inverser(a)+"."+l.Zone+".")
	if err != nil {
		return nil, absent(err)
	}
	for _, c := range codes {
		if !strings.HasPrefix(c, "127.") || strings.HasPrefix(c, "127.255.") { // DNS menteur, ou question refusée
			return nil, false
		}
	}
	return codes, true
}

// inverser : « 192.0.2.1 » → « 1.2.0.192 » ; IPv6 : un chiffre par étage.
func inverser(a netip.Addr) string {
	var l []string
	if a.Is4() {
		for _, o := range a.As4() {
			l = append(l, strconv.Itoa(int(o)))
		}
	} else {
		b := a.As16()
		l = strings.Split(hex.EncodeToString(b[:]), "")
	}
	slices.Reverse(l)
	return strings.Join(l, ".")
}

// lireCodes : chez Spamhaus, .10 et .11 veulent dire « adresse d'un
// particulier, pas d'un serveur de messagerie » : normal pour une box.
func lireCodes(l ListeNoire, codes []string) (Presence, bool) {
	p, trouve := Presence{Nom: l.Nom}, false
	for _, c := range codes {
		n := c[strings.LastIndexByte(c, '.')+1:]
		if l.Zone != "zen.spamhaus.org" {
			trouve = true
			continue
		}
		switch n {
		case "10", "11":
			continue
		case "4", "5", "6", "7":
			p.Sens = "machine piratée ou infectée"
		case "2", "3", "9":
			if p.Sens == "" {
				p.Sens = "envoi de spam"
			}
		}
		trouve = true
	}
	return p, trouve
}
