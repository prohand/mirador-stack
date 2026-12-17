// SPDX-License-Identifier: GPL-3.0-or-later

package bmc

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"time"

	ipmi "github.com/bougou/go-ipmi/pkg/client"
	"github.com/bougou/go-ipmi/pkg/types"

	"mirador-stack/internal/agent/config"
)

// IPMI 2.0 sur le réseau (« lanplus », UDP 623), pour les cartes sans
// Redfish. Bibliothèque github.com/bougou/go-ipmi (Apache-2.0) : session
// RMCP+ (authentification RAKP, chiffrement AES), puis deux lectures :
// « Get Chassis Status » (alimentation, défauts) et les capteurs du
// dépôt SDR (températures, ventilateurs, consommation). Une session par
// lecture, fermée ensuite. Jamais de commande d'action (ni marche /
// arrêt, ni console série). L'interface « tool » de la bibliothèque (qui
// lancerait ipmitool) n'est jamais choisie : seule « lanplus » l'est.

// ipmiLecteur : lecteur IPMI.
type ipmiLecteur struct {
	cfg config.Bmc
}

// NouveauIPMI : lecteur IPMI 2.0.
func NouveauIPMI(cfg config.Bmc) Lecteur { return &ipmiLecteur{cfg: cfg} }

func (l *ipmiLecteur) Fermer() {}

// Lire : une session, l'état du châssis, les capteurs, fermeture.
func (l *ipmiLecteur) Lire(ctx context.Context) (*Releve, error) {
	if strings.HasPrefix(l.cfg.MotDePasse, config.PrefixeSecretChiffre) {
		return nil, errSecret
	}
	ap, err := config.AdresseIPMI(l.cfg.Adresse)
	if err != nil {
		return nil, err
	}
	c, err := clientIPMI(ap, l.cfg)
	if err != nil {
		return nil, errIPMI
	}
	if err := connecterIPMI(ctx, c); err != nil {
		return nil, err
	}
	defer fermerIPMI(c)
	rel := &Releve{Sante: map[string]int{}}
	st, err := c.GetChassisStatus(ctx)
	if err != nil {
		return nil, errIPMI
	}
	allume := st.PowerIsOn
	rel.Allume = &allume
	alim := 0
	if st.PowerFault || st.PowerOverload || st.PowerControlFault || st.InterLock {
		alim = 2
	}
	rel.Alimentations = append(rel.Alimentations, Mesure{Nom: "châssis", Sante: alim})
	refroid := 0
	if st.CollingFanFault {
		refroid = 2
	}
	rel.Sante["refroidissement"] = refroid
	if st.DriveFault {
		rel.Sante["disques"] = 2
	} else {
		rel.Sante["disques"] = 0
	}
	// Capteurs : une erreur ici n'efface pas l'état du châssis.
	capteurs, err := c.GetSensors(ctx, ipmi.SensorFilterOptionIsReadingValid)
	if err != nil {
		rel.Sante["systeme"] = max(alim, refroid)
		return rel, nil
	}
	ajouterCapteursIPMI(rel, capteurs)
	return rel, nil
}

// clientIPMI : client « lanplus » réglé pour la lecture seule.
//
// Revue du 16/12, SPEC § 230 : session demandée au niveau « User »
// (WithMaxPrivilegeLevel). Sans réglage, la bibliothèque demande
// « Administrator » : avec un compte administrateur de la carte, la
// session pouvait tout faire. « User » suffit pour les deux lectures
// (état du châssis, capteurs du dépôt SDR) et refuse toute action.
func clientIPMI(ap netip.AddrPort, cfg config.Bmc) (*ipmi.Client, error) {
	c, err := ipmi.NewClient(ap.Addr().String(), int(ap.Port()), cfg.Utilisateur, cfg.MotDePasse)
	if err != nil {
		return nil, err
	}
	return c.WithInterface(ipmi.InterfaceLanplus).WithTimeout(10 * time.Second).
		WithMaxPrivilegeLevel(types.PrivilegeLevelUser), nil
}

// sessionIPMI : ouverture et fermeture d'une session (remplaçable en test).
type sessionIPMI interface {
	Connect(ctx context.Context) error
	Close(ctx context.Context) error
}

// connecterIPMI : ouvre la session. Revue du 16/12, SPEC § 230 : en cas
// d'échec, la connexion est fermée quand même (socket UDP ouverte, et
// session parfois déjà active sur la carte si l'échec vient après, au
// réglage du niveau de privilège) : avant, chaque échec en laissait une.
func connecterIPMI(ctx context.Context, c sessionIPMI) error {
	if err := c.Connect(ctx); err != nil {
		fermerIPMI(c)
		return motifConnexionIPMI(err)
	}
	return nil
}

// fermerIPMI : fermeture, 5 s au plus (même si la lecture a été coupée).
func fermerIPMI(c sessionIPMI) {
	fctx, fin := context.WithTimeout(context.Background(), 5*time.Second)
	_ = c.Close(fctx)
	fin()
}

// ajouterCapteursIPMI : températures (°C), ventilateurs (tr/min),
// consommation (W) ; santé selon les seuils (non critique : 1, critique
// ou irrécupérable : 2).
func ajouterCapteursIPMI(rel *Releve, capteurs []*types.Sensor) {
	pireSeuil := 0
	for _, s := range capteurs {
		if s == nil || s.NotPresent || !s.ReadingAvailable {
			continue
		}
		sante := santeSeuil(s.Threshold.ThresholdStatus)
		if sante > pireSeuil {
			pireSeuil = sante
		}
		nom := nomCapteur(s.Name)
		switch {
		case s.SensorType == types.SensorTypeTemperature && s.SensorUnit.BaseUnit == types.SensorUnitType_DegreesC:
			if len(rel.Temperatures) < maxTemperatures {
				rel.Temperatures = append(rel.Temperatures, Mesure{Nom: nom, Valeur: s.Value, Sante: sante})
			}
		case s.SensorType == types.SensorTypeFan && s.SensorUnit.BaseUnit == types.SensorUnitType_RPM:
			if len(rel.Ventilateurs) < maxVentilateurs {
				rel.Ventilateurs = append(rel.Ventilateurs, Mesure{Nom: nom, Valeur: s.Value, Unite: "rpm", Sante: sante})
			}
		case s.SensorUnit.BaseUnit == types.SensorUnitType_Watts && rel.Puissance == nil &&
			(strings.Contains(strings.ToLower(s.Name), "pwr") || strings.Contains(strings.ToLower(s.Name), "power")):
			w := s.Value
			rel.Puissance = &w
		}
	}
	rel.Sante["systeme"] = max(pireSeuil, rel.Sante["refroidissement"], rel.Alimentations[0].Sante)
}

// santeSeuil : état d'un capteur à seuils.
func santeSeuil(s types.SensorThresholdStatus) int {
	switch s {
	case types.SensorThresholdStatus_LNC, types.SensorThresholdStatus_UNC:
		return 1
	case types.SensorThresholdStatus_LCR, types.SensorThresholdStatus_UCR, types.SensorThresholdStatus_LNR, types.SensorThresholdStatus_UNR:
		return 2
	}
	return 0
}

// motifConnexionIPMI : identifiants refusés ou carte muette.
func motifConnexionIPMI(err error) error {
	t := strings.ToLower(err.Error())
	switch {
	case strings.Contains(t, "unauthorized") || strings.Contains(t, "password") || strings.Contains(t, "rakp") ||
		strings.Contains(t, "invalid name") || strings.Contains(t, "user"):
		return errIdentifiants
	case strings.Contains(t, "timeout") || strings.Contains(t, "i/o timeout") || strings.Contains(t, "deadline"):
		return errors.Join(errInjoignableIPMI, err)
	}
	return errors.Join(errIPMI, err)
}

var errInjoignableIPMI = errors.New("carte de gestion : pas de réponse IPMI")
