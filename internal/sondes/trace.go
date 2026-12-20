// SPDX-License-Identifier: GPL-3.0-or-later

package sondes

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"time"
)

// Chemin réseau vers la cible d'une sonde qui tombe en échec (demande du
// 20/12, SPEC § 248.8) : « où ça coince ? » (box, opérateur, hébergeur).
//
// Fait par le serveur ou par le collecteur, JAMAIS par l'agent (qui ne
// lance rien de lui-même vers le réseau). Méthode de « traceroute -I » :
// échos ICMP de durée de vie (TTL) croissante, par le socket « ping » sans
// droits de Linux (le même que les sondes ping) ; chaque routeur qui jette
// l'écho renvoie « délai dépassé », que le noyau remet au socket
// (IP_RECVERR, comme tracepath). Rien d'autre n'est envoyé : un écho par
// saut, 30 sauts au plus, une seconde d'attente par saut, arrêt après 5
// sauts muets de suite. Une seule cible : la première adresse permise de
// la sonde (mêmes refus que les essais).

const (
	// SautsMax : au-delà, la cible est trop loin (ou ne répond pas).
	SautsMax = 30
	// attenteSaut : attente de la réponse d'un saut.
	attenteSaut = time.Second
	// muetsMax : sauts sans réponse de suite avant d'abandonner.
	muetsMax = 5
	// IntervalleTraces : une trace automatique par sonde toutes les 15 min
	// au plus (une sonde qui bascule sans cesse ne fait pas plus).
	IntervalleTraces = 15 * time.Minute
	// DelaiTrace : durée maximale d'une trace.
	DelaiTrace = 45 * time.Second
)

// Saut : un routeur du chemin (Adresse vide : pas de réponse, « * »).
type Saut struct {
	Num     int
	Adresse string
	Duree   time.Duration // aller-retour
}

// Trace : chemin vers la cible d'une sonde.
type Trace struct {
	Le       time.Time
	Cible    string // adresse IP tracée
	Sauts    []Saut
	Atteinte bool   // la cible a répondu
	Erreur   string // trace impossible (nom inconnu, adresse refusée, ping interdit)
}

// tracesEnCours : deux traces à la fois au plus dans ce processus.
var tracesEnCours = make(chan struct{}, 2)

// HoteSonde : l'hôte visé par une sonde (URL, hôte:port, hôte, serveur DNS).
func HoteSonde(s Sonde) string {
	switch s.Type {
	case HTTP:
		u, err := url.Parse(s.Cible)
		if err != nil {
			return ""
		}
		return u.Hostname()
	case TCP, DNS:
		if h, _, err := net.SplitHostPort(s.Cible); err == nil {
			return h
		}
		return s.Cible
	case Ping:
		return s.Cible
	}
	return ""
}

// Tracer : chemin vers la cible de la sonde s (DelaiTrace au plus).
func Tracer(ctx context.Context, s Sonde, o Options) Trace {
	tr := Trace{Le: time.Now()}
	select {
	case tracesEnCours <- struct{}{}:
		defer func() { <-tracesEnCours }()
	case <-ctx.Done():
		tr.Erreur = "arrêt"
		return tr
	}
	ctx, fin := context.WithTimeout(ctx, DelaiTrace)
	defer fin()
	hote := HoteSonde(s)
	if hote == "" {
		tr.Erreur = "cible sans hôte"
		return tr
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, hote)
	if err != nil {
		tr.Erreur = court(err)
		return tr
	}
	var ip net.IP
	for _, a := range adressesPing(ips) {
		if o.Refuser == nil || !o.Refuser(a) {
			ip = a
			break
		}
	}
	if ip == nil {
		tr.Erreur = "aucune adresse permise"
		return tr
	}
	tr.Cible = ip.String()
	tr.Sauts, tr.Atteinte, err = tracerIP(ctx, ip)
	if err != nil {
		if errors.Is(err, ErrPingSansDroits) {
			tr.Erreur = ErrPingSansDroits.Error()
		} else {
			tr.Erreur = raccourcir(err.Error(), 120)
		}
	}
	return tr
}

// Valeurs d'une trace pour les métriques (job="sondes", sonde, trace = heure
// de la trace en secondes Unix : une trace se lit d'un bloc) :
//   - mirador_sonde_trace_saut{saut, adresse} : aller-retour en secondes
//     (adresse « * » et 0 : pas de réponse) ;
//   - mirador_sonde_trace_atteinte : 1 si la cible a répondu ;
//   - mirador_sonde_trace_erreur{erreur} : trace impossible.
type ValeurTrace struct {
	Nom        string
	Etiquettes [][2]string
	Valeur     float64
}

// ValeursTrace : les séries d'une trace (sans les étiquettes communes).
func ValeursTrace(t Trace) []ValeurTrace {
	var out []ValeurTrace
	for _, s := range t.Sauts {
		adr := s.Adresse
		if adr == "" {
			adr = "*"
		}
		out = append(out, ValeurTrace{"mirador_sonde_trace_saut", [][2]string{{"saut", fmt.Sprintf("%02d", s.Num)}, {"adresse", adr}}, s.Duree.Seconds()})
	}
	out = append(out, ValeurTrace{"mirador_sonde_trace_atteinte", nil, bool01(t.Atteinte)})
	if t.Erreur != "" {
		out = append(out, ValeurTrace{"mirador_sonde_trace_erreur", [][2]string{{"erreur", t.Erreur}}, 1})
	}
	return out
}

// EtiquetteTrace : valeur de l'étiquette « trace » (heure en secondes).
func EtiquetteTrace(t Trace) string { return strconv.FormatInt(t.Le.Unix(), 10) }
