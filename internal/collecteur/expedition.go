// SPDX-License-Identifier: GPL-3.0-or-later

package collecteur

import (
	"context"
	"log/slog"
	"path/filepath"
	"sync"
	"time"

	interdites "mirador-stack/internal/adresses" // nom court : « adresses » est déjà un type du paquet
	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/envoi"
	"mirador-stack/internal/agent/metrics"
	"mirador-stack/internal/agent/remotewrite"
	"mirador-stack/internal/collecteur/bmc"
	"mirador-stack/internal/collecteur/decouverte"
	"mirador-stack/internal/collecteur/ipamping"
	"mirador-stack/internal/collecteur/leazone"
	"mirador-stack/internal/collecteur/prom"
	"mirador-stack/internal/collecteur/sauvapi"
	"mirador-stack/internal/collecteur/snmp"
	"mirador-stack/internal/collecteur/sondes"
	"mirador-stack/internal/collecteur/unifi"
	"mirador-stack/internal/collecteur/vsphere"
	essais "mirador-stack/internal/sondes"
)

// Expedition : un lot relevé pour un équipement (SNMP, sonde) est encodé
// et mis dans la file d'envoi du collecteur (même remote write).
func Expedition(file *envoi.File, journal *slog.Logger) func(*metrics.Batch) {
	var mu sync.Mutex
	var enc remotewrite.Encoder
	return func(b *metrics.Batch) {
		mu.Lock()
		defer mu.Unlock()
		if !file.Ajouter(enc.Encode(file.Prendre(), b)) {
			journal.Warn("lot d'un équipement trop gros pour le tampon, abandonné", "points", b.Len())
		}
	}
}

// TournerReleves : SNMP (une tâche par équipement), contrôleur UniFi,
// Leazone, exporteurs Prometheus, sondes de certificats et de services,
// scan ping de l'IPAM,
// jusqu'à l'arrêt de ctx.
func TournerReleves(ctx context.Context, cfg config.Agent, envoyer func(*metrics.Batch), journal *slog.Logger, decl *Declencheurs) {
	var wg sync.WaitGroup
	for _, c := range cfg.Collecteur.SNMP {
		r := &snmp.Releveur{Cible: c, Envoyer: envoyer, Journal: journal}
		wg.Add(1)
		go func() { defer wg.Done(); r.Tourner(ctx) }()
	}
	if u := cfg.Collecteur.UniFi; u != nil {
		wg.Add(1)
		go func() { defer wg.Done(); unifi.Tourner(ctx, *u, envoyer, journal) }()
	}
	// Leazone (SPEC § 163) : étendues et baux DHCP, sous le nom de
	// l'équipement rattaché, job="leazone".
	if l := cfg.Collecteur.Leazone; l != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			leazone.Tourner(ctx, *l, repeter(ctx, rythme(l.Intervalle, config.IntervalleLeazoneDefaut), repetitionTous, envoyer), journal)
		}()
	}
	// Veto local (revue du 28/11, M4) : « MIRADOR_SONDES=non » dans le
	// fichier local du collecteur (fichier de root, le serveur ne peut pas
	// le changer) : aucune sonde demandée par le serveur n'est faite.
	if !cfg.SondesActives && (len(cfg.Collecteur.Sondes) > 0 || len(cfg.Collecteur.Services) > 0 || cfg.Collecteur.PingIPAM != nil ||
		len(cfg.Collecteur.Exporteurs) > 0 || cfg.Collecteur.Decouverte != nil || len(cfg.Collecteur.Bmc) > 0 || len(cfg.Collecteur.VSphere) > 0 || len(cfg.Collecteur.SauvegardesAPI) > 0) && journal != nil {
		journal.Warn("sondes demandées par le serveur ignorées (MIRADOR_SONDES=non)",
			"certificats", len(cfg.Collecteur.Sondes), "services", len(cfg.Collecteur.Services),
			"scan_ping", cfg.Collecteur.PingIPAM != nil, "exporteurs", len(cfg.Collecteur.Exporteurs), "decouverte", cfg.Collecteur.Decouverte != nil, "cartes_gestion", len(cfg.Collecteur.Bmc), "vsphere", len(cfg.Collecteur.VSphere), "sauvegardes_api", len(cfg.Collecteur.SauvegardesAPI))
	}
	// Exporteurs Prometheus (SPEC § 178) : une tâche par exporteur, séries
	// sous le nom de l'équipement rattaché, job = nom de l'exporteur. Même
	// veto que les sondes : l'adresse lue est choisie par le serveur.
	// Départs étalés de 2 s (40 s pour 20) : les lectures ne tombent pas
	// toutes au même moment (pic de mémoire divisé d'autant).
	for i, e := range cfg.Collecteur.Exporteurs {
		if !cfg.SondesActives {
			break
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Duration(i) * 2 * time.Second):
			}
			prom.Tourner(ctx, e, envoyer, journal)
		}()
	}
	// Cartes de gestion (iDRAC, iLO, Redfish, IPMI ; SPEC § 199) : même veto
	// que les exporteurs (adresse choisie par le serveur) ; départs étalés.
	for i, c := range cfg.Collecteur.Bmc {
		if !cfg.SondesActives {
			break
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Duration(i) * 3 * time.Second):
			}
			bmc.Tourner(ctx, c, repeter(ctx, rythme(c.Intervalle, config.IntervalleBmcDefaut), repetitionTous, envoyer), journal)
		}()
	}
	// Hôtes VMware ESXi / vCenter (API vSphere, SPEC § 214.8) : même veto
	// (adresse choisie par le serveur) ; départs étalés.
	for i, v := range cfg.Collecteur.VSphere {
		if !cfg.SondesActives {
			break
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Duration(i)*3*time.Second + time.Second):
			}
			vsphere.Tourner(ctx, v, repeter(ctx, rythme(v.Intervalle, config.IntervalleVSphereDefaut), repetitionTous, envoyer), journal)
		}()
	}
	// Serveurs Veeam et Commvault (API REST, SPEC § 257) : même veto ;
	// départs étalés.
	for i, sv := range cfg.Collecteur.SauvegardesAPI {
		if !cfg.SondesActives {
			break
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Duration(i)*3*time.Second + 2*time.Second):
			}
			sauvapi.Tourner(ctx, sv, repeter(ctx, rythme(sv.Intervalle, config.IntervalleSauvegardesAPIDefaut), repetitionTous, envoyer), journal)
		}()
	}
	// Scan ping de l'IPAM (SPEC § 163) : refusé par le même veto ; séries
	// sous le nom du collecteur (instance posée par le serveur).
	if p := cfg.Collecteur.PingIPAM; cfg.SondesActives && p != nil {
		wg.Add(1)
		go func() { defer wg.Done(); ipamping.Tourner(ctx, *p, envoyer, journal) }()
	}
	// Découverte des services du LAN (SPEC § 197) : même veto ; ports et
	// adresses jamais choisis par le serveur (liste fixe, table ARP).
	if d := cfg.Collecteur.Decouverte; cfg.SondesActives && d != nil {
		wg.Add(1)
		go func() { defer wg.Done(); decouverte.Tourner(ctx, *d, cfg.RacineProc, envoyer, journal) }()
	}
	if cfg.SondesActives && len(cfg.Collecteur.Sondes) > 0 {
		wg.Add(1)
		go func() { defer wg.Done(); sondes.Tourner(ctx, cfg.Collecteur.Sondes, envoyer, journal) }()
	}
	// Sondes de services (SPEC § 48) : une tâche par sonde, séries sous le
	// nom du collecteur (instance posée par le serveur), job="sondes".
	// Contenu attendu : refus local ou un changement par heure au plus
	// (SPEC § 181, revue du 10/12, contenu.go).
	if cfg.SondesActives && len(cfg.Collecteur.Services) > 0 {
		g := GardeContenu{SansContenu: !cfg.ChecksContient, Fichier: FichierContenu(cfg.FichierConfigDistante), Journal: journal}
		if g.Fichier != "" {
			g.Dossier = filepath.Dir(g.Fichier)
		}
		wg.Add(1)
		go func() { defer wg.Done(); tournerServices(ctx, cfg.Collecteur.Services, g, envoyer, decl) }()
	}
	wg.Wait()
}

// OptionsSonde : limites des sondes du collecteur (revue du 28/11, M4) :
// boucle locale, adresse non spécifiée et lien local (métadonnées des
// clouds : 169.254.169.254) toujours refusés, à chaque connexion et
// redirection comprise ; le LAN reste permis (c'est le but des sondes).
func OptionsSonde(maintenant <-chan struct{}) essais.Options {
	return essais.Options{Refuser: interdites.LocaleOuLienLocal, Maintenant: maintenant}
}

// LotTrace : séries d'une trace (SPEC § 248.8) : job="sondes", sonde,
// trace (heure), puis saut et adresse ; l'instance est posée par le serveur.
func LotTrace(s essais.Sonde, tr essais.Trace, t time.Time) *metrics.Batch {
	b := metrics.NewBatch(len(tr.Sauts)+2, []metrics.Label{metrics.L("job", "sondes"), metrics.L("sonde", s.Nom),
		metrics.L("trace", essais.EtiquetteTrace(tr))})
	b.Reset(t.UnixMilli())
	for _, v := range essais.ValeursTrace(tr) {
		ls := make([]metrics.Label, 0, len(v.Etiquettes))
		for _, e := range v.Etiquettes {
			ls = append(ls, metrics.L(e[0], e[1]))
		}
		b.Add(v.Nom, v.Valeur, ls...)
	}
	return b
}

// LotSonde : séries d'un essai (job="sondes", sonde, type, cible).
func LotSonde(s essais.Sonde, r essais.Resultat, t time.Time) *metrics.Batch {
	base := []metrics.Label{metrics.L("job", "sondes")}
	for _, e := range essais.Etiquettes(s) {
		base = append(base, metrics.L(e[0], e[1]))
	}
	b := metrics.NewBatch(4, base)
	b.Reset(t.UnixMilli())
	for nom, v := range essais.Valeurs(s, r) {
		b.Add(nom, v)
	}
	if !r.OK { // raison de l'échec (page Sondes)
		b.Add("mirador_sonde_erreur", 1, metrics.L("erreur", r.Erreur))
	}
	return b
}
