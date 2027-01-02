// SPDX-License-Identifier: GPL-3.0-or-later

// Package sauvapi : serveurs de sauvegarde Veeam Backup & Replication et
// Commvault (SPEC § 257), Hyper Backup et Active Backup for Business d'un NAS
// Synology (SPEC § 628), lus par le collecteur avec leur API, en lecture seule. Jamais d'action : ni
// lancement, ni arrêt, ni réglage.
//
// Les travaux deviennent des tâches au format commun des agents (mêmes
// séries que les timers systemd, vzdump ou Veeam Agent) : le serveur les
// range dans la page Sauvegardes, et les règles des tâches (en échec, en
// retard) s'appliquent sans rien de plus.
//
// Séries (instance = équipement rattaché, job = « sauvegardes_api »,
// logiciel = veeam, commvault ou synology) :
//
//	up                                            1 lu, 0 en échec
//	mirador_releve_erreur{motif}                  en échec (heure)
//	mirador_sauvapi_duree_secondes                durée de la lecture
//	mirador_sauvapi_info{version}                 version du logiciel
//	mirador_sauvapi_certificat_info{empreinte}    certificat vu
//	mirador_sauvapi_travaux                       travaux lus
//	mirador_depot_octets{depot,type}              type = total ou libre
//	mirador_depot_en_ligne{depot}                 1 en ligne, 0 hors ligne
//
// Tâches (source = logiciel, ou « hyperbackup » et « activebackup » pour
// Synology ; tache = nom du travail) :
//
//	mirador_tache_debut_timestamp_seconds, mirador_tache_fin_timestamp_seconds,
//	mirador_tache_code (0 réussie, 1 en échec, 2 avec des erreurs),
//	mirador_tache_prochaine_timestamp_seconds, mirador_tache_message{message},
//	mirador_tache_info{stockage,planning,commentaire}, mirador_tache_resume{rang,nom,valeur}
package sauvapi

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

const (
	job         = "sauvegardes_api"
	longueurMax = 120 // noms (travail, dépôt)
	messageMax  = 300 // message d'échec
)

// Travail : un travail de sauvegarde (une tâche pour mirador).
type Travail struct {
	Nom, Genre, Depot string
	Debut, Fin        time.Time // dernière exécution (Debut après Fin : en cours)
	Prochaine         time.Time
	Code              int
	Message           string
	EnCours           bool
	Objets            int
	// Source : vide, le logiciel ; Synology a deux outils sur un même NAS.
	Source string
	// Resume : chiffres montrés avec la tâche (noms traduits par le serveur).
	Resume []Info
}

// Info : un chiffre du résumé d'une tâche.
type Info struct{ Nom, Valeur string }

// Depot : un dépôt (Veeam) ou un pool de stockage (Commvault).
type Depot struct {
	Nom             string
	Capacite, Libre float64 // octets
	EnLigne, AEtat  bool
}

// Releve : ce qu'une lecture a trouvé.
type Releve struct {
	Version   string
	Travaux   []Travail
	Depots    []Depot
	Empreinte string
}

// lecteur : un logiciel (Veeam, Commvault ou Synology). Un relevé rendu avec
// une erreur est incomplet : ce qui a été lu est envoyé, la lecture reste « en
// échec » et sa cause est montrée.
type lecteur interface {
	releve(ctx context.Context) (*Releve, error)
	fermer()
}

func nouveauLecteur(c *client) lecteur {
	switch c.cfg.Logiciel {
	case config.LogicielCommvault:
		return &commvault{c: c}
	case config.LogicielSynology:
		return nouveauSynology(c)
	}
	return &veeam{c: c}
}

// couper : texte affichable, sans caractère de contrôle, borné.
func couper(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == utf8.RuneError {
			return ' '
		}
		return r
	}, strings.TrimSpace(s))
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		s = string(r[:n])
	}
	return s
}

func propre(s string) string     { return couper(s, longueurMax) }
func propreLong(s string) string { return couper(s, messageMax) }
func itoa(n int64) string        { return strconv.FormatInt(n, 10) }

// Ajouter : séries d'un relevé réussi.
func (r *Releve) Ajouter(b *metrics.Batch, logiciel string) {
	if r.Version != "" {
		b.Add("mirador_sauvapi_info", 1, metrics.L("version", propre(r.Version)))
	}
	b.Add("mirador_sauvapi_travaux", float64(len(r.Travaux)))
	for _, t := range r.Travaux {
		source := t.Source
		if source == "" {
			source = logiciel
		}
		l := []metrics.Label{metrics.L("source", source), metrics.L("tache", t.Nom)}
		if !t.Debut.IsZero() {
			b.Add("mirador_tache_debut_timestamp_seconds", float64(t.Debut.Unix()), l...)
		}
		if !t.Fin.IsZero() {
			b.Add("mirador_tache_fin_timestamp_seconds", float64(t.Fin.Unix()), l...)
			b.Add("mirador_tache_code", float64(t.Code), l...)
		}
		if !t.Prochaine.IsZero() {
			b.Add("mirador_tache_prochaine_timestamp_seconds", float64(t.Prochaine.Unix()), l...)
		}
		if t.Message != "" && !t.Fin.IsZero() {
			b.Add("mirador_tache_message", 1, append(append([]metrics.Label{}, l...), metrics.L("message", t.Message))...)
		}
		comment := t.Genre
		if t.Objets > 0 {
			comment = strings.TrimSpace(comment + " · " + strconv.Itoa(t.Objets) + " objet(s)")
		}
		b.Add("mirador_tache_info", 1, append(append([]metrics.Label{}, l...), metrics.L("stockage", t.Depot),
			metrics.L("planning", ""), metrics.L("commentaire", strings.TrimPrefix(comment, " · ")))...)
		for i, x := range t.Resume {
			b.Add("mirador_tache_resume", 1, append(append([]metrics.Label{}, l...), metrics.L("rang", strconv.Itoa(i+1)),
				metrics.L("nom", x.Nom), metrics.L("valeur", x.Valeur))...)
		}
	}
	for _, d := range r.Depots {
		b.Add("mirador_depot_octets", d.Capacite, metrics.L("depot", d.Nom), metrics.L("type", "total"))
		b.Add("mirador_depot_octets", d.Libre, metrics.L("depot", d.Nom), metrics.L("type", "libre"))
		if d.AEtat {
			v := 0.0
			if d.EnLigne {
				v = 1
			}
			b.Add("mirador_depot_en_ligne", v, metrics.L("depot", d.Nom))
		}
	}
	if r.Empreinte != "" {
		b.Add("mirador_sauvapi_certificat_info", 1, metrics.L("empreinte", r.Empreinte))
	}
}

// Tourner : une lecture par intervalle jusqu'à l'arrêt de ctx.
func Tourner(ctx context.Context, cfg config.SauvegardeAPI, envoyer func(*metrics.Batch), journal *slog.Logger) {
	intervalle := time.Duration(cfg.Intervalle)
	if intervalle == 0 {
		intervalle = config.IntervalleSauvegardesAPIDefaut
	}
	c := nouveauClient(cfg)
	l := nouveauLecteur(c)
	defer func() { l.fermer(); c.fermerConnexions() }()
	t := time.NewTicker(intervalle)
	defer t.Stop()
	dernier := ""
	for {
		if !tour(ctx, cfg, c, l, envoyer, journal, &dernier) {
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
func tour(ctx context.Context, cfg config.SauvegardeAPI, c *client, l lecteur, envoyer func(*metrics.Batch), journal *slog.Logger, dernier *string) bool {
	debut := time.Now()
	b := metrics.NewBatch(256, []metrics.Label{metrics.L("instance", cfg.Machine), metrics.L("job", job), metrics.L("logiciel", cfg.Logiciel)})
	b.Reset(debut.UnixMilli())
	lctx, fin := context.WithTimeout(ctx, 2*time.Minute)
	var r *Releve
	var err error
	if strings.HasPrefix(cfg.MotDePasse, config.PrefixeSecretChiffre) {
		err = errSecret // le serveur n'a pas pu le déchiffrer : rien n'est envoyé
	} else {
		r, err = lireProtege(lctx, l)
	}
	fin()
	if err != nil && ctx.Err() != nil {
		return false
	}
	texte := ""
	if err != nil {
		b.Add("up", 0)
		b.Add("mirador_releve_erreur", float64(time.Now().Unix()), metrics.L("motif", Motif(err)))
		texte = err.Error()
		if e := c.epingle.Vue(); e != "" { // certificat vu même en échec (épinglage)
			b.Add("mirador_sauvapi_certificat_info", 1, metrics.L("empreinte", e))
		}
		if r != nil { // lecture incomplète (un des deux outils d'un NAS)
			r.Ajouter(b, cfg.Logiciel)
		}
	} else {
		b.Add("up", 1)
		r.Empreinte = c.epingle.Vue()
		r.Ajouter(b, cfg.Logiciel)
	}
	if texte != *dernier && journal != nil {
		if err != nil {
			journal.Warn("sauvegardes : lecture en échec", "equipement", cfg.Machine, "logiciel", cfg.Logiciel, "erreur", err)
		} else {
			journal.Info("sauvegardes : lecture rétablie", "equipement", cfg.Machine, "logiciel", cfg.Logiciel)
		}
	}
	*dernier = texte
	b.Add("mirador_sauvapi_duree_secondes", time.Since(debut).Seconds())
	envoyer(b)
	return true
}

// lireProtege : une panique (réponse mal formée) devient une erreur, le
// collecteur continue.
func lireProtege(ctx context.Context, l lecteur) (r *Releve, err error) {
	defer func() {
		if p := recover(); p != nil {
			r, err = nil, errReponse
		}
	}()
	return l.releve(ctx)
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
	case errors.Is(err, errCode2FA):
		return "code2fa"
	case errors.Is(err, errBloque):
		return "bloque"
	case errors.Is(err, errMdpExpire):
		return "mdp_expire"
	case errors.Is(err, errSansOutil):
		return "sans_outil"
	case errors.Is(err, errEmpreinte):
		return "empreinte"
	case errors.Is(err, errReponse):
		return "reponse"
	case errors.Is(err, errAPI):
		return "api"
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
