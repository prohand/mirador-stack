// SPDX-License-Identifier: GPL-3.0-or-later

// Package ipamping : scan ping des sous-réseaux de l'IPAM par le collecteur
// (SPEC § 163), coupé par défaut. Un écho ICMP par adresse, par le socket
// « ping » sans droits (le même que les sondes), 16 à la fois, 1 s
// d'attente. Seules les adresses qui répondent sont envoyées
// (mirador_ipam_ping_vu = 1). Effet de bord voulu : leurs MAC entrent dans
// la table ARP du collecteur (relevée par les voisins).
package ipamping

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"sync"
	"syscall"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/metrics"
	"mirador-stack/internal/gardien"
	essais "mirador-stack/internal/sondes"
)

// Réglages du scan (SPEC § 163).
const (
	Simultanes = 16          // pings en même temps
	Attente    = time.Second // attente d'une réponse
	serie      = "mirador_ipam_ping_vu"
	job        = "ipam_ping"
)

// pinger : un écho vers une adresse (remplacé dans les tests : le socket
// « ping » n'est pas permis partout).
var pinger = essais.PingAdresse

// sansDroits : le noyau refuse le socket « ping » (EACCES, EPERM :
// réglage net.ipv4.ping_group_range) ; aucun ping ne passera.
//
// Revue du 16/12, SPEC § 230.3 : essais.PingAdresse marquait
// ErrPingSansDroits TOUTE erreur d'ouverture du socket ; un manque passager
// (trop de fichiers ouverts, mémoire) arrêtait le scan entier avec un
// message faux sur les droits. PingAdresse ne la marque plus que pour
// EACCES/EPERM (vérifié ici aussi) ; une autre erreur ne compte que pour
// son adresse.
func sansDroits(err error) bool {
	return errors.Is(err, essais.ErrPingSansDroits) && (errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EPERM))
}

// Scanner : pingue chaque adresse (Simultanes à la fois, Attente chacune)
// et renvoie celles qui répondent, dans l'ordre de la liste. Socket « ping »
// refusé par le noyau : arrêt tout de suite, avec l'erreur.
func Scanner(ctx context.Context, adresses []netip.Addr) ([]netip.Addr, error) {
	repond := make([]bool, len(adresses))
	travail := make(chan int)
	ctxS, arreter := context.WithCancel(ctx)
	defer arreter()
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		echecPP error // socket refusé (une fois suffit)
	)
	for range min(Simultanes, len(adresses)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range travail {
				ctxP, fin := context.WithTimeout(ctxS, Attente)
				err := essai(ctxP, adresses[i])
				fin()
				if err == nil {
					repond[i] = true // une case par adresse : pas de partage
					continue
				}
				if sansDroits(err) {
					mu.Lock()
					echecPP = err
					mu.Unlock()
					arreter()
				}
			}
		}()
	}
envoi:
	for i := range adresses {
		select {
		case travail <- i:
		case <-ctxS.Done():
			break envoi
		}
	}
	close(travail)
	wg.Wait()
	if echecPP != nil {
		return nil, echecPP
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var out []netip.Addr
	for i, ok := range repond {
		if ok {
			out = append(out, adresses[i])
		}
	}
	return out, nil
}

// Lot : une série par adresse qui a répondu, sans « instance » : le
// serveur range les séries d'un collecteur sous son nom.
func Lot(repondants []netip.Addr, t time.Time) *metrics.Batch {
	b := metrics.NewBatch(len(repondants), []metrics.Label{metrics.L("job", job)})
	b.Reset(t.UnixMilli())
	for _, a := range repondants {
		b.Add(serie, 1, metrics.L("adresse", a.String()))
	}
	return b
}

// Tourner : un scan tout de suite, puis à chaque intervalle (1 h par
// défaut), jusqu'à l'arrêt. Les adresses viennent de cfg, déjà contrôlées
// (config.PingIPAM.Adresses).
func Tourner(ctx context.Context, cfg config.PingIPAM, envoyer func(*metrics.Batch), journal *slog.Logger) {
	adresses, err := cfg.Adresses()
	if err != nil || len(adresses) == 0 {
		if err != nil && journal != nil {
			journal.Warn("scan ping de l'IPAM ignoré", "erreur", err)
		}
		return
	}
	intervalle := time.Duration(cfg.Intervalle)
	if intervalle == 0 {
		intervalle = config.IntervallePingDefaut
	}
	t := time.NewTicker(intervalle)
	defer t.Stop()
	for {
		debut := time.Now()
		rep, err := Scanner(ctx, adresses)
		switch {
		case ctx.Err() != nil:
			return
		case err != nil:
			if journal != nil {
				journal.Warn("scan ping de l'IPAM en échec", "erreur", err)
			}
		default:
			if len(rep) > 0 {
				envoyer(Lot(rep, time.Now()))
			}
			if journal != nil {
				journal.Info("scan ping de l'IPAM fait", "adresses", len(adresses), "repondent", len(rep),
					"duree", time.Since(debut).Round(time.Second))
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// essai : une adresse ; une erreur imprévue ne compte que pour elle.
func essai(ctx context.Context, a netip.Addr) (err error) {
	defer gardien.RattraperErreur("scan ping", &err)
	return pinger(ctx, net.IP(a.AsSlice()))
}
