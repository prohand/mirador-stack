// SPDX-License-Identifier: GPL-3.0-or-later

// Package bmc : cartes de gestion des serveurs (iDRAC, iLO, XClarity,
// Supermicro…) lues par le collecteur (SPEC § 199), en Redfish (HTTPS) ou
// en IPMI 2.0 (UDP 623). Lecture seule : le collecteur ne demande que des
// états et des mesures, jamais d'action.
//
// Séries (instance = équipement rattaché, job = « bmc ») :
//
//	up                                         1 lu, 0 en échec
//	mirador_releve_erreur{motif}               en échec (heure)
//	mirador_bmc_duree_secondes                 durée de la lecture
//	mirador_bmc_info{protocole,fabricant,modele,firmware}
//	mirador_bmc_allume                         1 sous tension, 0 éteint
//	mirador_bmc_sante{partie}                  0 OK, 1 avertissement, 2 critique
//	mirador_bmc_capteur_sante{type,capteur}    idem, par capteur
//	mirador_bmc_temperature_celsius{capteur}
//	mirador_bmc_ventilateur{capteur,unite}     tr/min ou %
//	mirador_bmc_puissance_watts                consommation
//	mirador_bmc_certificat_info{empreinte}     certificat vu (Redfish)
package bmc

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/metrics"
)

// Plafonds par lecture.
const (
	maxTemperatures    = 64
	maxVentilateurs    = 32
	maxAlimentations   = 8
	longueurMaxCapteur = 48
	job                = "bmc"
)

// Types de capteurs (étiquette « type »).
const (
	TypeTemperature  = "temperature"
	TypeVentilateur  = "ventilateur"
	TypeAlimentation = "alimentation"
)

// Releve : ce qu'une lecture a trouvé (commun à Redfish et IPMI).
type Releve struct {
	Fabricant, Modele, Firmware string
	Allume                      *bool
	Sante                       map[string]int // partie → 0, 1, 2
	Temperatures                []Mesure
	Ventilateurs                []Mesure
	Alimentations               []Mesure // Valeur inutilisée
	Puissance                   *float64
	Empreinte                   string
}

// Mesure : un capteur.
type Mesure struct {
	Nom    string
	Valeur float64
	Unite  string // ventilateurs : « rpm » ou « pourcent »
	Sante  int    // -1 : inconnue
}

// santeRedfish : « OK » 0, « Warning » 1, « Critical » 2, sinon -1.
func santeRedfish(s string) int {
	switch strings.ToLower(s) {
	case "ok":
		return 0
	case "warning":
		return 1
	case "critical":
		return 2
	}
	return -1
}

// nomCapteur : nom affichable, sans caractère de contrôle, borné.
func nomCapteur(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == utf8.RuneError {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	if r := []rune(s); len(r) > longueurMaxCapteur {
		s = string(r[:longueurMaxCapteur])
	}
	return s
}

// nomsUniques : deux capteurs du même nom (« Fan », « Fan ») deviennent
// « Fan » et « Fan (2) » : une série chacun. Un capteur déjà nommé
// « Fan (2) » par la carte garde son nom.
func nomsUniques(ms []Mesure) {
	pris := map[string]bool{} // noms donnés par la carte, puis ceux ajoutés ici
	for i := range ms {
		if ms[i].Nom == "" {
			ms[i].Nom = "capteur"
		}
		pris[ms[i].Nom] = true
	}
	vus := map[string]int{}
	for i := range ms {
		n := ms[i].Nom
		vus[n]++
		if vus[n] == 1 {
			continue
		}
		nom := n + " (" + strconv.Itoa(vus[n]) + ")"
		for pris[nom] {
			vus[n]++
			nom = n + " (" + strconv.Itoa(vus[n]) + ")"
		}
		pris[nom] = true
		ms[i].Nom = nom
	}
}

// Ajouter : séries d'un relevé.
func (r *Releve) Ajouter(b *metrics.Batch, protocole string) {
	b.Add("mirador_bmc_info", 1, metrics.L("protocole", protocole), metrics.L("fabricant", nomCapteur(r.Fabricant)),
		metrics.L("modele", nomCapteur(r.Modele)), metrics.L("firmware", nomCapteur(r.Firmware)))
	if r.Allume != nil {
		v := 0.0
		if *r.Allume {
			v = 1
		}
		b.Add("mirador_bmc_allume", v)
	}
	for partie, s := range r.Sante {
		if s >= 0 {
			b.Add("mirador_bmc_sante", float64(s), metrics.L("partie", partie))
		}
	}
	nomsUniques(r.Temperatures)
	nomsUniques(r.Ventilateurs)
	nomsUniques(r.Alimentations)
	for _, t := range r.Temperatures {
		b.Add("mirador_bmc_temperature_celsius", t.Valeur, metrics.L("capteur", t.Nom))
		if t.Sante >= 0 {
			b.Add("mirador_bmc_capteur_sante", float64(t.Sante), metrics.L("type", TypeTemperature), metrics.L("capteur", t.Nom))
		}
	}
	for _, v := range r.Ventilateurs {
		if v.Unite != "" {
			b.Add("mirador_bmc_ventilateur", v.Valeur, metrics.L("capteur", v.Nom), metrics.L("unite", v.Unite))
		}
		if v.Sante >= 0 {
			b.Add("mirador_bmc_capteur_sante", float64(v.Sante), metrics.L("type", TypeVentilateur), metrics.L("capteur", v.Nom))
		}
	}
	for _, a := range r.Alimentations {
		if a.Sante >= 0 {
			b.Add("mirador_bmc_capteur_sante", float64(a.Sante), metrics.L("type", TypeAlimentation), metrics.L("capteur", a.Nom))
		}
	}
	if r.Puissance != nil {
		b.Add("mirador_bmc_puissance_watts", *r.Puissance)
	}
	if r.Empreinte != "" {
		b.Add("mirador_bmc_certificat_info", 1, metrics.L("empreinte", r.Empreinte))
	}
}

// Lecteur : une façon de lire une carte.
type Lecteur interface {
	Lire(ctx context.Context) (*Releve, error)
	Fermer()
}

// Nouveau : lecteur selon le protocole.
func Nouveau(cfg config.Bmc) Lecteur {
	if cfg.Protocole == config.ProtocoleIPMI {
		return NouveauIPMI(cfg)
	}
	return NouveauRedfish(cfg)
}

// Erreurs repérables (motifs envoyés au serveur).
var (
	errIdentifiants = errors.New("carte de gestion : identifiants refusés")
	errDroits       = errors.New("carte de gestion : accès interdit")
	errEmpreinte    = errors.New("certificat de la carte différent de l'empreinte épinglée")
	errReponse      = errors.New("carte de gestion : réponse illisible ou trop grande")
	errSecret       = errors.New("mot de passe de la carte non déchiffré par le serveur")
	errIPMI         = errors.New("carte de gestion : erreur IPMI")
)

// Tourner : une lecture par intervalle jusqu'à l'arrêt de ctx.
func Tourner(ctx context.Context, cfg config.Bmc, envoyer func(*metrics.Batch), journal *slog.Logger) {
	intervalle := time.Duration(cfg.Intervalle)
	if intervalle == 0 {
		intervalle = config.IntervalleBmcDefaut
	}
	l := Nouveau(cfg)
	defer l.Fermer()
	t := time.NewTicker(intervalle)
	defer t.Stop()
	dernier := ""
	for {
		if !tour(ctx, cfg, l, envoyer, journal, &dernier) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// tour : une lecture et son envoi ; faux si coupée par l'arrêt.
func tour(ctx context.Context, cfg config.Bmc, l Lecteur, envoyer func(*metrics.Batch), journal *slog.Logger, dernier *string) bool {
	debut := time.Now()
	b := metrics.NewBatch(64, []metrics.Label{metrics.L("instance", cfg.Machine), metrics.L("job", job)})
	b.Reset(debut.UnixMilli())
	lctx, fin := context.WithTimeout(ctx, 45*time.Second)
	r, err := lireProtege(lctx, l)
	fin()
	if err != nil && ctx.Err() != nil {
		return false
	}
	texte := ""
	if err != nil {
		b.Add("up", 0)
		b.Add("mirador_releve_erreur", float64(time.Now().Unix()), metrics.L("motif", Motif(err)))
		texte = err.Error()
		if r != nil && r.Empreinte != "" { // certificat vu même en échec (épinglage)
			b.Add("mirador_bmc_certificat_info", 1, metrics.L("empreinte", r.Empreinte))
		}
	} else {
		b.Add("up", 1)
		r.Ajouter(b, cfg.Protocole)
	}
	if texte != *dernier && journal != nil {
		if err != nil {
			journal.Warn("carte de gestion : lecture en échec", "equipement", cfg.Machine, "protocole", cfg.Protocole, "erreur", err)
		} else {
			journal.Info("carte de gestion : lecture rétablie", "equipement", cfg.Machine)
		}
	}
	*dernier = texte
	b.Add("mirador_bmc_duree_secondes", time.Since(debut).Seconds())
	envoyer(b)
	return true
}

// lireProtege : une lecture ; une panique de la bibliothèque (réponse
// mal formée d'une carte) devient une erreur, le collecteur continue.
func lireProtege(ctx context.Context, l Lecteur) (r *Releve, err error) {
	defer func() {
		if p := recover(); p != nil {
			r, err = nil, errIPMI
		}
	}()
	return l.Lire(ctx)
}

// Motif : cause courte d'un échec (étiquette « motif »).
func Motif(err error) string {
	var dns *net.DNSError
	var ne net.Error
	switch {
	case err == nil:
		return ""
	case errors.Is(err, errSecret):
		return "secret"
	case errors.Is(err, errIdentifiants):
		return "identifiants"
	case errors.Is(err, errDroits):
		return "droits"
	case errors.Is(err, errEmpreinte):
		return "empreinte"
	case errors.Is(err, errReponse):
		return "reponse"
	case errors.Is(err, errInjoignableIPMI):
		return "injoignable"
	case errors.Is(err, errIPMI):
		return "ipmi"
	case errors.As(err, &dns):
		return "dns"
	case strings.Contains(err.Error(), "hors du LAN refusée"):
		return "hors_lan"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "refuse"
	case errors.As(err, &ne) && ne.Timeout():
		return "injoignable"
	case errors.Is(err, syscall.EHOSTUNREACH), errors.Is(err, syscall.ENETUNREACH):
		return "injoignable"
	case strings.Contains(err.Error(), "→ HTTP "):
		return "http"
	}
	return "autre"
}
