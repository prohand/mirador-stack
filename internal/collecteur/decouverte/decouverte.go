// SPDX-License-Identifier: GPL-3.0-or-later

// Package decouverte : services du LAN trouvés par le collecteur (SPEC
// § 197), pour proposer des sondes en un clic.
//
// Doucement, et seulement sur des appareils déjà connus :
//   - adresses : la table ARP du collecteur (appareils avec qui il a déjà
//     échangé, ou qui ont répondu au scan ping de l'IPAM), IPv4 privées
//     seulement, sans les siennes, 1 024 au plus ;
//   - ports : une liste fixe de ports TCP courants (Ports), jamais choisie
//     par le serveur ;
//   - une simple ouverture de connexion TCP, fermée tout de suite, sans rien
//     envoyer ; 1 s d'attente ; 4 appareils à la fois, ports d'un appareil
//     l'un après l'autre ;
//   - une fois par jour (réglable de 6 h à 7 jours), le premier passage 10
//     min après le démarrage.
//
// Envoyé : mirador_decouverte_port{adresse, port} = 1 par port ouvert, et
// mirador_decouverte_essais = nombre d'appareils essayés (dernier passage).
package decouverte

import (
	"bufio"
	"context"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/metrics"
)

// Ports : ports TCP essayés (liste fixe).
var Ports = []int{
	22,   // SSH
	53,   // DNS
	80,   // web
	443,  // web (HTTPS), aussi iDRAC, iLO, interfaces d'administration
	445,  // partage Windows (SMB)
	631,  // impression (IPP)
	1883, // MQTT
	3389, // bureau à distance (RDP)
	5000, // Synology DSM
	5001, // Synology DSM (HTTPS)
	8006, // Proxmox VE
	8007, // Proxmox Backup Server
	8080, // web
	8123, // Home Assistant
	8443, // web (HTTPS), contrôleur UniFi
	9100, // imprimante (impression brute)
	9443, // Portainer
}

// Réglages du passage.
const (
	MaxAdresses  = 1024
	Simultanes   = 4
	Attente      = time.Second
	pauseAdresse = 100 * time.Millisecond
	premierDelai = 10 * time.Minute
	serie        = "mirador_decouverte_port"
	serieEssais  = "mirador_decouverte_essais"
	job          = "decouverte"
)

// essayer : ouverture d'une connexion TCP (remplacée dans les tests).
var essayer = func(ctx context.Context, a netip.AddrPort) bool {
	d := net.Dialer{Timeout: Attente}
	c, err := d.DialContext(ctx, "tcp", a.String())
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

// Trouve : un port ouvert.
type Trouve struct {
	Adresse netip.Addr
	Port    int
}

// Adresses : appareils de la table ARP (lignes complètes), IPv4 du LAN
// (privées ou CGNAT), sans les adresses de la machine, sans doublon, triées,
// MaxAdresses au plus.
func Adresses(proc string, siennes []netip.Addr) ([]netip.Addr, error) {
	f, err := os.Open(filepath.Join(proc, "net", "arp")) // #nosec G304 -- /proc du système (ou celui des tests)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	vues := map[netip.Addr]bool{}
	for _, a := range siennes {
		vues[a.Unmap()] = true
	}
	var out []netip.Addr
	sc := bufio.NewScanner(f)
	premiere := true
	for sc.Scan() {
		if premiere { // en-tête
			premiere = false
			continue
		}
		ch := strings.Fields(sc.Text())
		if len(ch) < 6 {
			continue
		}
		drapeaux, err := strconv.ParseUint(strings.TrimPrefix(ch[2], "0x"), 16, 32)
		if err != nil || drapeaux&0x2 == 0 { // ATF_COM : entrée complète
			continue
		}
		a, err := netip.ParseAddr(ch[0])
		if err != nil || !a.Is4() || vues[a] || !config.PingLAN(a) || a.IsLoopback() || a.IsMulticast() {
			continue
		}
		vues[a] = true
		out = append(out, a)
	}
	slices.SortFunc(out, func(x, y netip.Addr) int { return x.Compare(y) })
	if len(out) > MaxAdresses {
		out = out[:MaxAdresses]
	}
	return out, sc.Err()
}

// Passer : essaie Ports sur chaque adresse (Simultanes à la fois) et
// renvoie les ports ouverts, dans l'ordre (adresse, port).
func Passer(ctx context.Context, adresses []netip.Addr) []Trouve {
	resultats := make([][]int, len(adresses))
	travail := make(chan int)
	var wg sync.WaitGroup
	for range min(Simultanes, len(adresses)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range travail {
				for _, p := range Ports {
					if ctx.Err() != nil {
						return
					}
					if essayer(ctx, netip.AddrPortFrom(adresses[i], uint16(p))) { // #nosec G115 -- ports de la liste fixe
						resultats[i] = append(resultats[i], p)
					}
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(pauseAdresse):
				}
			}
		}()
	}
envoi:
	for i := range adresses {
		select {
		case travail <- i:
		case <-ctx.Done():
			break envoi
		}
	}
	close(travail)
	wg.Wait()
	var out []Trouve
	for i, ports := range resultats {
		for _, p := range ports {
			out = append(out, Trouve{Adresse: adresses[i], Port: p})
		}
	}
	return out
}

// Lot : une série par port ouvert, plus le nombre d'appareils essayés. Sans
// « instance » : le serveur range les séries d'un collecteur sous son nom.
func Lot(trouves []Trouve, essayes int, t time.Time) *metrics.Batch {
	b := metrics.NewBatch(len(trouves)+1, []metrics.Label{metrics.L("job", job)})
	b.Reset(t.UnixMilli())
	b.Add(serieEssais, float64(essayes))
	for _, x := range trouves {
		b.Add(serie, 1, metrics.L("adresse", x.Adresse.String()), metrics.L("port", strconv.Itoa(x.Port)))
	}
	return b
}

// siennes : adresses IPv4 de la machine (jamais essayées).
func siennes() []netip.Addr {
	var out []netip.Addr
	as, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	for _, a := range as {
		if p, err := netip.ParsePrefix(a.String()); err == nil {
			out = append(out, p.Addr().Unmap())
		}
	}
	return out
}

// Tourner : un passage 10 min après le démarrage, puis à chaque intervalle,
// jusqu'à l'arrêt.
func Tourner(ctx context.Context, cfg config.Decouverte, proc string, envoyer func(*metrics.Batch), journal *slog.Logger) {
	intervalle := time.Duration(cfg.Intervalle)
	if intervalle == 0 {
		intervalle = config.IntervalleDecouverteDefaut
	}
	attente := premierDelai
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(attente):
		}
		attente = intervalle
		debut := time.Now()
		adresses, err := Adresses(proc, siennes())
		if err != nil {
			if journal != nil {
				journal.Warn("découverte des services : table ARP illisible", "erreur", err)
			}
			continue
		}
		trouves := Passer(ctx, adresses)
		if ctx.Err() != nil {
			return
		}
		envoyer(Lot(trouves, len(adresses), time.Now()))
		if journal != nil {
			journal.Info("découverte des services faite", "appareils", len(adresses), "ports_ouverts", len(trouves),
				"duree", time.Since(debut).Round(time.Second))
		}
	}
}
