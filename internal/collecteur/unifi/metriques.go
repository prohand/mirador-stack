// SPDX-License-Identifier: GPL-3.0-or-later

package unifi

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/metrics"
)

// Bornes d'un relevé (protection mémoire et nombre de séries).
// SPEC § 181 (revue du 10/12) : bornes appliquées dès la lecture de la
// réponse (plus seulement dans Ajouter), y compris aux listes d'un
// appareil et au nombre de sites.
const (
	maxSites        = 50
	maxAppareils    = 300
	maxClients      = 1000
	maxSante        = 32 // sous-systèmes (wlan, lan, wan, www, vpn…)
	maxPorts        = 64
	maxTemperatures = 16
	maxRadios       = 8
	// Clients connus (SPEC § 187) : 20 000 décodés au plus (un élément est
	// lu puis oublié s'il n'a pas de nom), 2 000 nommés gardés.
	maxConnusLus = 20000
	maxConnus    = 2000
	// maxPointsReleve : points d'un relevé au plus, tous sites compris.
	// Un point pèse ~290 octets : 40 000 points ≈ 11 Mio. Sans cette borne,
	// 300 appareils de 64 ports (57 Kio de JSON) donnaient ~160 000 points
	// par site. Large pour un réseau domestique ou de petit bureau (20
	// appareils de 24 ports et 1 000 clients : ~10 000 points).
	maxPointsReleve = 40000
)

// propre : texte d'étiquette (UTF-8, sans caractère de contrôle, 64 au plus).
func propre(s string) string { return metrics.Propre(s, 64) }

// Ajouter : métriques d'un site, noms et étiquettes d'unpoller.
func Ajouter(b *metrics.Batch, site string, d Donnees) {
	ajouter(b, site, d, b.Len()+maxPointsReleve)
}

// ajouter : comme Ajouter, en s'arrêtant (au début d'un appareil ou d'un
// client) dès que le lot atteint plafond points. Rend false si le lot est
// plein.
func ajouter(b *metrics.Batch, site string, d Donnees, plafond int) bool {
	L := metrics.L
	s := L("site_name", propre(site))
	nomsAP := map[string]string{}
	// Deux appareils du même nom sur un site donnaient les mêmes séries : le
	// second n'était pas suivi. La fin de leur adresse MAC les distingue
	// (SPEC § 625).
	fois := map[string]int{}
	for _, a := range d.Appareils[:min(len(d.Appareils), maxAppareils)] {
		fois[propre(a.Nom)]++
	}
	for i, a := range d.Appareils {
		if i >= maxAppareils || b.Len() >= plafond {
			break
		}
		nom := propre(a.Nom)
		if nom == "" {
			nom = propre(a.Mac)
		} else if fois[nom] > 1 && a.Mac != "" {
			mac := propre(a.Mac)
			nom = metrics.Propre(nom, 54) + " (" + mac[max(0, len(mac)-5):] + ")"
		}
		nomsAP[a.Mac] = nom
		n, t := L("name", nom), L("type", propre(a.Type))
		b.Add("unpoller_device_info", 1, n, t, s, L("model", propre(a.Modele)), L("version", propre(a.Version)), L("ip", propre(a.IP)), L("mac", propre(a.Mac)))
		if a.Etat != 1 { // déconnecté : seulement l'info (comme unpoller)
			continue
		}
		// Vue physique (SPEC § 214.6) : branchement de l'appareil, valeur
		// = vitesse du lien en Mbit/s (0 : inconnue).
		if parent := propre(a.Uplink.Mac); parent != "" {
			port := ""
			if a.Uplink.PortDistant > 0 {
				port = strconv.Itoa(int(a.Uplink.PortDistant))
			}
			typ := "filaire"
			if a.Uplink.Type == "wireless" {
				typ = "wifi"
			}
			b.Add("mirador_unifi_lien_info", float64(a.Uplink.Vitesse), L("name", nom), L("mac", propre(a.Mac)),
				L("parent_mac", parent), L("parent_port", port), L("type", typ), L("genre", "equipement"), s)
		}
		b.Add("unpoller_device_uptime_seconds", float64(a.Uptime), n, t, s)
		b.Add("unpoller_device_cpu_utilization_ratio", float64(a.SystemeStats.CPU)/100, n, t, s)
		b.Add("unpoller_device_memory_utilization_ratio", float64(a.SystemeStats.Mem)/100, n, t, s)
		b.Add("unpoller_device_receive_bytes_total", float64(a.RxOctets), n, t, s)
		b.Add("unpoller_device_transmit_bytes_total", float64(a.TxOctets), n, t, s)
		b.Add("unpoller_device_stations", float64(a.Stations), n, t, s, L("station_type", "user"))
		b.Add("unpoller_device_stations", float64(a.Invites), n, t, s, L("station_type", "guest"))
		up := 0.0
		if a.Upgradable {
			up = 1
		}
		b.Add("unpoller_device_upgradeable", up, n, t, s)
		for _, tp := range a.Temperatures {
			b.Add("unpoller_device_temperature_celsius", float64(tp.Valeur), n, t, s, L("temp_area", propre(tp.Nom)), L("temp_type", propre(tp.Type)))
		}
		if len(a.Temperatures) == 0 && a.TemperatureGenerale > 0 {
			b.Add("unpoller_device_temperature_celsius", float64(a.TemperatureGenerale), n, t, s, L("temp_area", "general"), L("temp_type", "board"))
		}
		for j, p := range a.Ports {
			if j >= maxPorts {
				break
			}
			num, pn := L("port_num", strconv.Itoa(int(p.Numero))), L("port_name", propre(p.Nom))
			b.Add("unpoller_device_port_receive_bytes_total", float64(p.Rx), n, t, s, num, pn)
			b.Add("unpoller_device_port_transmit_bytes_total", float64(p.Tx), n, t, s, num, pn)
			b.Add("unpoller_device_port_receive_errors_total", float64(p.RxErreurs), n, t, s, num, pn)
			b.Add("unpoller_device_port_transmit_errors_total", float64(p.TxErreurs), n, t, s, num, pn)
			b.Add("unpoller_device_port_receive_dropped_total", float64(p.RxRejets), n, t, s, num, pn)
			b.Add("unpoller_device_port_transmit_dropped_total", float64(p.TxRejets), n, t, s, num, pn)
			b.Add("unpoller_device_port_port_speed_bps", float64(p.Vitesse)*1e6, n, t, s, num, pn)
			if p.PoE > 0 {
				b.Add("unpoller_device_port_poe_watts", float64(p.PoE), n, t, s, num, pn)
			}
			// Vue physique : LAG (port maître) et adresses apprises.
			if p.AgregePar > 0 {
				b.Add("mirador_unifi_port_lag_info", 1, n, s, num, L("lag", strconv.Itoa(int(p.AgregePar))))
			}
			macs := p.Macs.Macs
			total := p.Macs.Total
			if total == 0 && p.DerniereConnexion.Mac != "" {
				macs, total = []string{p.DerniereConnexion.Mac}, 1
			}
			if total > 0 {
				b.Add("mirador_unifi_port_macs", float64(total), n, s, num)
			}
			if total <= maxMacsPort {
				for _, m := range macs {
					if m := propre(m); m != "" {
						b.Add("mirador_unifi_port_mac_info", 1, n, s, num, L("mac", m))
					}
				}
			}
		}
		for _, r := range a.Radios {
			radio := r.Radio
			if radio == "" {
				radio = r.Nom
			}
			b.Add("unpoller_device_radio_channel_utilization_total_ratio", float64(r.CU)/100, n, t, s, L("radio", propre(radio)))
		}
	}
	for i, c := range d.Clients {
		if i >= maxClients || b.Len() >= plafond {
			break
		}
		nom := propre(c.Nom)
		alias := "true" // « name » : alias saisi dans le contrôleur
		if nom == "" {
			nom, alias = propre(c.NomHote), "false"
		}
		// IPAM (SPEC § 163) : nom, MAC et IP du client, une série par
		// client qui a une adresse. Nom vide s'il n'en a pas (la MAC ne
		// sert pas de nom à l'adresse). « alias » (SPEC § 164) : true si
		// le nom est l'alias saisi dans UniFi, false si c'est le nom d'hôte
		// (l'IPAM peut alors préférer le nom du bail DHCP).
		if ip := propre(c.IP); ip != "" {
			b.Add("mirador_unifi_client_info", 1, L("name", nom), L("alias", alias), L("mac", propre(c.Mac)), L("ip", ip), s)
		}
		if nom == "" {
			nom = propre(c.Mac)
		}
		filaire := "false"
		if c.Filaire {
			filaire = "true"
		}
		lbl := []metrics.Label{L("name", nom), L("mac", propre(c.Mac)), s, L("wired", filaire), L("essid", propre(c.ESSID)),
			L("ap_name", nomsAP[c.APMac]), L("radio", propre(c.Radio))}
		// Vue physique (SPEC § 214.6) : switch et port d'un client filaire,
		// borne d'un client Wi-Fi.
		if parent, port, typ := propre(c.SwMac), "", "filaire"; c.Filaire && parent != "" {
			if c.SwPort > 0 {
				port = strconv.Itoa(int(c.SwPort))
			}
			b.Add("mirador_unifi_lien_info", 0, L("name", nom), L("mac", propre(c.Mac)), L("parent_mac", parent),
				L("parent_port", port), L("type", typ), L("genre", "client"), s)
		} else if ap := propre(c.APMac); !c.Filaire && ap != "" {
			b.Add("mirador_unifi_lien_info", 0, L("name", nom), L("mac", propre(c.Mac)), L("parent_mac", ap),
				L("parent_port", ""), L("type", "wifi"), L("genre", "client"), s)
		}
		b.Add("unpoller_client_uptime_seconds", float64(c.Uptime), lbl...)
		b.Add("unpoller_client_receive_bytes_total", float64(c.Rx), lbl...)
		b.Add("unpoller_client_transmit_bytes_total", float64(c.Tx), lbl...)
		if !c.Filaire {
			b.Add("unpoller_client_radio_signal_db", float64(c.Signal), lbl...)
			b.Add("unpoller_client_satisfaction_ratio", float64(c.Satisfaction)/100, lbl...)
		}
	}
	for i, h := range d.Sante {
		if i >= maxSante || b.Len() >= plafond {
			break
		}
		b.Add("unpoller_site_disconnected", float64(h.Deconnectes), s, L("subsystem", propre(h.Sous)))
	}
	// Clients connus nommés (SPEC § 187), en dernier (les moins utiles si
	// le lot est plein) : l'IPAM nomme par leur MAC les adresses vues par
	// ARP ou DHCP d'un appareil hors ligne dans UniFi.
	for i, c := range d.Connus {
		if i >= maxConnus || b.Len() >= plafond {
			break
		}
		if nom, mac := propre(c.Nom), propre(c.Mac); nom != "" && mac != "" {
			b.Add("mirador_unifi_client_connu", 1, L("name", nom), L("mac", mac), s)
		}
	}
	return b.Len() < plafond
}

// Tourner : relevé du contrôleur à son rythme (un lot par relevé, instance
// = équipement rattaché, job="unifi"), jusqu'à l'arrêt.
func Tourner(ctx context.Context, cfg config.UniFi, envoyer func(*metrics.Batch), journal *slog.Logger) {
	intervalle := time.Duration(cfg.Intervalle)
	if intervalle == 0 {
		intervalle = time.Minute
	}
	t := time.NewTicker(intervalle)
	defer t.Stop()
	// Un seul client (une session) pour tous les relevés ; session fermée
	// à l'arrêt.
	c := Nouveau(cfg)
	defer func() {
		fin, annuler := context.WithTimeout(context.Background(), 5*time.Second)
		defer annuler()
		c.Deconnecter(fin)
	}()
	dernier := ""
	for {
		debut := time.Now()
		b := metrics.NewBatch(1024, []metrics.Label{metrics.L("instance", cfg.Machine), metrics.L("job", "unifi")})
		b.Reset(debut.UnixMilli())
		err := c.Releve(ctx, b)
		if err != nil && ctx.Err() != nil {
			return // relevé coupé par l'arrêt : pas de faux « up=0 » (relecture du 21/11)
		}
		up := 1.0
		if err != nil {
			if _, partiel := errors.AsType[*sitesEnErreur](err); !partiel {
				up = 0
			}
			if err.Error() != dernier && journal != nil {
				journal.Warn("UniFi : relevé en échec", "controleur", cfg.Adresse, "erreur", err)
			}
			dernier = err.Error()
		} else {
			dernier = ""
		}
		b.Add("up", up)
		b.Add("unpoller_scrape_duration_seconds", time.Since(debut).Seconds())
		envoyer(b)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Releve : un relevé avec un client neuf (session ouverte puis fermée).
func Releve(ctx context.Context, cfg config.UniFi, b *metrics.Batch) error {
	c := Nouveau(cfg)
	defer c.Deconnecter(ctx)
	return c.Releve(ctx, b)
}

// Releve : sites, puis chaque site (ceux de la liste, sinon tous), avec la
// session déjà ouverte ; ouverte au besoin, rouverte une fois si le
// contrôleur la refuse (expirée).
func (c *Client) Releve(ctx context.Context, b *metrics.Batch) error {
	if strings.HasPrefix(c.cfg.MotDePasse, config.PrefixeSecretChiffre) || strings.HasPrefix(c.cfg.CleAPI, config.PrefixeSecretChiffre) {
		return errSecret
	}
	ctxR, fin := context.WithTimeout(ctx, 50*time.Second)
	defer fin()
	for essai := 0; ; essai++ {
		if !c.connecte {
			if err := c.Connecter(ctxR); err != nil {
				return err
			}
			c.connecte = true
		}
		debut := b.Len()
		err := c.lireSites(ctxR, b)
		if _, partiel := errors.AsType[*sitesEnErreur](err); partiel {
			return err // les autres sites sont dans le lot
		}
		if err != nil {
			// Rien de ce relevé ne reste dans le lot : un essai refait
			// après une reconnexion n'ajoute rien en double, et un relevé
			// en échec n'envoie que « up=0 » (comme avant).
			b.Samples = b.Samples[:debut]
		}
		if errors.Is(err, errSession) && essai == 0 {
			c.connecte = false
			continue
		}
		return err
	}
}

// lireSites : sites lus et ajoutés au lot un par un (SPEC § 181, revue
// du 10/12 : avant, tous les sites étaient gardés en mémoire avant d'être
// écrits) ; 50 sites au plus, maxPointsReleve points au plus.
//
// Un site en erreur (retiré depuis, droits manquants) est sauté et nommé
// dans l'erreur : avant, il faisait perdre tous les autres (SPEC § 625).
func (c *Client) lireSites(ctx context.Context, b *metrics.Batch) error {
	sites := c.cfg.Sites
	if len(sites) == 0 {
		tous, err := c.Sites(ctx)
		if err != nil {
			return err
		}
		for _, s := range tous {
			sites = append(sites, s.Nom)
		}
	}
	if len(sites) > maxSites {
		sites = sites[:maxSites]
	}
	plafond := b.Len() + maxPointsReleve
	rates, lus := &sitesEnErreur{}, 0
	for _, s := range sites {
		d, err := c.LireSite(ctx, s)
		if err != nil {
			rates.noms = append(rates.noms, s)
			if rates.err == nil || errors.Is(err, errSession) {
				rates.err = err
			}
			continue
		}
		lus++
		d.Connus = c.connusDe(ctx, s, time.Now())
		if !ajouter(b, s, d, plafond) {
			break // lot plein : sites suivants ignorés
		}
	}
	switch {
	case len(rates.noms) == 0:
		return nil
	case lus == 0: // session refusée partout : elle a expiré (voir Releve)
		return rates.err
	}
	return rates
}

// sitesEnErreur : sites qui n'ont pas pu être lus, les autres l'ont été.
type sitesEnErreur struct {
	noms []string
	err  error // la première
}

func (e *sitesEnErreur) Error() string {
	return "site(s) pas lu(s) : " + strings.Join(e.noms, ", ") + " (" + e.err.Error() + "), les autres le sont"
}

func (e *sitesEnErreur) Unwrap() error { return e.err }

type erreurTexte string

func (e erreurTexte) Error() string { return string(e) }

const errSecret = erreurTexte("mots de passe UniFi non déchiffrés par le serveur")
