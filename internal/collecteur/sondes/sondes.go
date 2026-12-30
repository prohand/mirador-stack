// SPDX-License-Identifier: GPL-3.0-or-later

// Package sondes : certificats TLS des services du LAN, lus par le
// collecteur (SPEC § 23.15) : échéance, sujet et émetteur, avec les noms de
// métriques de la sonde actuelle (job="certs") : règles et tableau
// « Certificats » inchangés. Le certificat est lu sans être validé (seule
// son échéance compte, il peut être fait maison).
package sondes

import (
	"context"
	"crypto/tls"
	"errors"
	"log/slog"
	"net"
	"sync"
	"time"

	"mirador-stack/internal/adresses"
	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/metrics"
	"mirador-stack/internal/gardien"
)

// Rythme et délai ; tailleMaxNom : sujet et émetteur gardés au plus.
const (
	Intervalle   = 5 * time.Minute
	Delai        = 10 * time.Second
	tailleMaxNom = 128
)

// controleLAN : contrôle de l'adresse jointe (remplacé dans les tests, qui
// sondent la boucle locale).
var controleLAN = config.ControleLAN

// Resultat : lecture d'un certificat.
type Resultat struct {
	Fin             time.Time
	Sujet, Emetteur string
	Duree           time.Duration
}

// toutesSuites : tout ce que Go connaît, même ce qu'il ne propose plus de
// lui-même. Un vieux switch ou une vieille imprimante (échange de clé RSA
// seulement) refusait la connexion : échéance jamais lue (revue du 25/12,
// n° 54). Réservé à cette lecture : rien n'est envoyé, ni mot de passe ni
// demande. Les clients qui s'identifient (paquet epingle) gardent les
// suites sûres de Go. L'ordre de préférence reste celui de Go : un
// équipement récent n'en utilise pas une plus faible.
func toutesSuites() (out []uint16) {
	for _, l := range [][]*tls.CipherSuite{tls.CipherSuites(), tls.InsecureCipherSuites()} {
		for _, c := range l {
			out = append(out, c.ID)
		}
	}
	return out
}

// Sonder : poignée de main TLS, certificat du serveur lu (pas validé).
func Sonder(ctx context.Context, s config.Sonde) (Resultat, error) {
	debut := time.Now()
	hote, _, err := net.SplitHostPort(s.Adresse)
	if err != nil {
		return Resultat{}, err
	}
	nom := s.Nom
	if nom == "" && net.ParseIP(hote) == nil {
		nom = hote
	}
	// Adresse réellement jointe : du LAN seulement (revue du 28/11).
	d := tls.Dialer{NetDialer: &net.Dialer{Timeout: Delai, Control: controleLAN},
		// #nosec G402 -- lecture de l'échéance seulement : un certificat fait
		// maison ou périmé doit justement être lu ; rien n'est envoyé.
		Config: &tls.Config{InsecureSkipVerify: true, ServerName: nom, MinVersion: tls.VersionTLS10, CipherSuites: toutesSuites()}}
	ctxD, fin := context.WithTimeout(ctx, Delai)
	defer fin()
	conn, err := d.DialContext(ctxD, "tcp", s.Adresse)
	if err != nil {
		return Resultat{Duree: time.Since(debut)}, err
	}
	defer conn.Close()
	etat := conn.(*tls.Conn).ConnectionState()
	if len(etat.PeerCertificates) == 0 {
		return Resultat{Duree: time.Since(debut)}, errors.New("aucun certificat présenté")
	}
	c := etat.PeerCertificates[0]
	// Sujet et émetteur d'un certificat non vérifié (choisis par le
	// service sondé) : nettoyés et coupés à 128 octets avant de devenir des
	// étiquettes (SPEC § 181, revue du 10/12).
	return Resultat{Fin: c.NotAfter, Sujet: metrics.Propre(c.Subject.String(), tailleMaxNom), Emetteur: metrics.Propre(c.Issuer.String(), tailleMaxNom),
		Duree: time.Since(debut)}, nil
}

// Ajouter : métriques d'une sonde (job="certs", path = adresse sondée).
func Ajouter(b *metrics.Batch, s config.Sonde, r Resultat, err error) {
	chemin := metrics.L("path", s.Adresse)
	b.Add("probe_duration_seconds", r.Duree.Seconds(), chemin)
	if err != nil {
		b.Add("probe_success", 0, chemin)
		return
	}
	b.Add("probe_success", 1, chemin)
	b.Add("ssl_cert_not_after_timestamp_seconds", float64(r.Fin.Unix()), chemin)
	b.Add("probe_ssl_last_chain_info", 1, chemin, metrics.L("subject", r.Sujet), metrics.L("issuer", r.Emetteur))
}

// Tourner : toutes les sondes toutes les 5 min ; un lot par sonde
// (instance = équipement), passé à envoyer.
//
// Revue du 29/11 (A5) : 8 sondes à la fois au plus (même méthode que
// checks.passer de l'agent). Une par une, un VLAN éteint (10 s par sonde,
// jusqu'à 100 sondes) faisait durer le cycle ~17 min au lieu de 5 : séries
// périmées et alertes qui clignotaient. Pire cas maintenant : 100 / 8 × 10 s
// ≈ 2 min. Coût : 8 connexions TLS et 8 petites goroutines au plus.
func Tourner(ctx context.Context, sondes []config.Sonde, envoyer func(*metrics.Batch), journal *slog.Logger) {
	t := time.NewTicker(Intervalle)
	defer t.Stop()
	p := &passage{envoyer: envoyer, journal: journal, echecs: map[string]string{}}
	for {
		p.passer(ctx, sondes)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// paralleles : sondes en cours en même temps, au plus.
const paralleles = 8

// sonder : la sonde réelle (remplacée dans les tests).
var sonder = Sonder

// passage : état gardé d'un cycle à l'autre. Le verrou protège echecs et
// les appels à envoyer (un lot à la fois, comme avant).
type passage struct {
	envoyer func(*metrics.Batch)
	journal *slog.Logger
	mu      sync.Mutex
	echecs  map[string]string // adresse → dernière erreur sans adresses ('' : réussie)
}

// passer : toutes les sondes, 8 à la fois au plus ; rend la main quand
// toutes sont finies. Arrêt demandé (ctx) : plus aucune sonde lancée, et
// celles en cours n'envoient rien.
func (p *passage) passer(ctx context.Context, sondes []config.Sonde) {
	place := make(chan struct{}, paralleles)
	var wg sync.WaitGroup
	defer wg.Wait()
	for _, s := range sondes {
		select {
		case <-ctx.Done():
			return
		case place <- struct{}{}:
		}
		wg.Add(1)
		go func(s config.Sonde) {
			defer func() { <-place; wg.Done() }()
			defer gardien.Rattraper("sondes de certificats")
			r, err := sonder(ctx, s)
			// Arrêt pendant l'essai (redémarrage du collecteur) : rien
			// envoyé, sinon un faux échec (relecture du 21/11).
			if err != nil && ctx.Err() != nil {
				return
			}
			b := metrics.NewBatch(8, []metrics.Label{metrics.L("instance", s.Machine), metrics.L("job", "certs")})
			b.Reset(time.Now().UnixMilli())
			Ajouter(b, s, r, err)
			p.noter(s, b, err)
		}(s)
	}
}

// noter : envoie le lot d'une sonde et écrit au journal un échec nouveau
// (une erreur qui se répète n'est écrite qu'une fois).
//
// Revue du 16/12, SPEC § 230.3 : les erreurs sont comparées sans leurs
// adresses (adresses.SansAdresses, comme le SNMP) : le port local changeait
// à chaque essai (« read tcp …:51022->… : connection reset »), la même
// panne était donc réécrite toutes les 5 minutes.
func (p *passage) noter(s config.Sonde, b *metrics.Batch, err error) {
	msg, forme := "", ""
	if err != nil {
		msg = err.Error()
		forme = adresses.SansAdresses(msg)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.envoyer(b)
	if forme != p.echecs[s.Adresse] && forme != "" && p.journal != nil {
		p.journal.Warn("sonde de certificat en échec", "adresse", s.Adresse, "erreur", msg)
	}
	p.echecs[s.Adresse] = forme
}
