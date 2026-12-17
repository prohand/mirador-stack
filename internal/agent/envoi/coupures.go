// SPDX-License-Identifier: GPL-3.0-or-later

package envoi

import (
	"crypto/x509"
	"errors"
	"log/slog"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"mirador-stack/internal/protocole"
)

// Coupures (SPEC § 195) : périodes sans envoi réussi des métriques, avec
// leur cause, gardées en mémoire jusqu'à ce que le serveur les ait reçues.
//
//   - premier échec : une coupure commence (heure, cause) ;
//   - échecs suivants : comptés ; une cause nouvelle est ajoutée (3 au plus,
//     ex. « délai dépassé, puis passerelle ») ;
//   - premier envoi réussi : la coupure finit. Gardée si elle a duré au
//     moins DureeMinCoupure (un essai raté suivi d'un succès 1 s plus tard
//     n'intéresse personne).
//
// Le lien (distant) envoie les coupures finies après un battement réussi,
// puis les retire. Au plus protocole.MaxCoupures gardées (les plus
// anciennes sont oubliées). Rien sur le disque : une coupure en cours
// pendant un redémarrage de l'agent est perdue (le serveur voit quand même
// le trou dans les données).
//
// Coût : un verrou et une petite structure par échec ; aucune écriture.
type Coupures struct {
	// Horloge : nil = time.Now (remplacée dans les tests).
	Horloge func() time.Time
	// Journal : une ligne quand l'envoi revient après une coupure. nil :
	// rien.
	Journal *slog.Logger

	mu      sync.Mutex
	encours *protocole.Coupure
	finies  []protocole.Coupure
}

// DureeMinCoupure : coupure plus courte ignorée.
const DureeMinCoupure = time.Minute

func (c *Coupures) maintenant() time.Time {
	if c.Horloge != nil {
		return c.Horloge()
	}
	return time.Now()
}

// Noter : à appeler après chaque envoi de métriques (err nil : réussi).
// Sans effet sur un Coupures nil.
func (c *Coupures) Noter(err error) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	t := c.maintenant().Unix()
	if err == nil {
		if c.encours == nil {
			return
		}
		e := c.encours
		c.encours = nil
		e.Fin = t
		if time.Duration(e.Fin-e.Debut)*time.Second < DureeMinCoupure {
			return
		}
		c.finies = append(c.finies, *e)
		if c.Journal != nil {
			c.Journal.Info("envoi rétabli après une coupure", "debut", time.Unix(e.Debut, 0).Format(time.DateTime),
				"duree", (time.Duration(e.Fin-e.Debut) * time.Second).String(), "causes", strings.Join(e.Causes, ","), "echecs", e.Echecs)
		}
		if n := len(c.finies) - protocole.MaxCoupures; n > 0 {
			c.finies = append(c.finies[:0], c.finies[n:]...)
		}
		return
	}
	cause, code := CauseEchec(err)
	if c.encours == nil {
		c.encours = &protocole.Coupure{Debut: t}
	}
	e := c.encours
	e.Echecs++
	if code != 0 {
		e.HTTP = code
	}
	if len(e.Causes) < protocole.MaxCausesCoupure && !slices.Contains(e.Causes, cause) {
		e.Causes = append(e.Causes, cause)
	}
}

// Finies : copie des coupures finies, pas encore reçues par le serveur.
func (c *Coupures) Finies() []protocole.Coupure {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.finies) == 0 {
		return nil
	}
	out := make([]protocole.Coupure, len(c.finies))
	for i, e := range c.finies {
		out[i] = e
		out[i].Causes = append([]string(nil), e.Causes...)
	}
	return out
}

// Recues : retire ces coupures (rendues par Finies, reçues par le
// serveur). Celles notées entre-temps restent.
//
// Revue du 16/12, SPEC § 230.3 : retrait par identité (début et fin), plus
// « les n plus anciennes » : une coupure finie pendant l'envoi, file pleine
// (MaxCoupures), poussait la plus vieille dehors ; la nouvelle était alors
// retirée sans avoir été envoyée.
func (c *Coupures) Recues(envoyees []protocole.Coupure) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.finies = slices.DeleteFunc(c.finies, func(f protocole.Coupure) bool {
		return slices.ContainsFunc(envoyees, func(e protocole.Coupure) bool { return e.Debut == f.Debut && e.Fin == f.Fin })
	})
}

// ErreurHTTP : réponse HTTP en erreur du serveur (code et début du texte).
type ErreurHTTP struct {
	Code  int
	Texte string
}

func (e *ErreurHTTP) Error() string {
	return "HTTP " + strconv.Itoa(e.Code) + " : " + e.Texte
}

// CauseEchec : cause d'un échec d'envoi (code fixe du protocole) et code
// HTTP s'il y a eu une réponse (0 sinon).
func CauseEchec(err error) (string, int) {
	var h *ErreurHTTP
	if errors.As(err, &h) {
		switch {
		case h.Code == 401:
			return protocole.CauseToken, h.Code
		case h.Code == 403 && strings.Contains(h.Texte, "adresse non autorisée"):
			return protocole.CauseAdresse, h.Code
		case h.Code == 403 && (strings.Contains(h.Texte, "token") || strings.Contains(h.Texte, "autre machine")):
			return protocole.CauseToken, h.Code
		case h.Code == 409:
			return protocole.CauseHorloge, h.Code
		case h.Code == 429:
			return protocole.CauseLimite, h.Code
		case h.Code == 503 && h.Texte != "" && !strings.HasPrefix(h.Texte, "<"):
			return protocole.CauseOccupe, h.Code // texte de mirador (pas une page HTML d'un proxy)
		case h.Code == 502 || h.Code == 503 || h.Code == 504:
			return protocole.CausePasserelle, h.Code
		}
		return protocole.CauseHTTP, h.Code
	}
	var dns *net.DNSError
	var inconnue x509.UnknownAuthorityError
	var nom x509.HostnameError
	var invalide x509.CertificateInvalidError
	m := ""
	if err != nil {
		m = err.Error()
	}
	switch {
	case errors.As(err, &dns):
		return protocole.CauseDNS, 0
	case strings.Contains(m, "proxyconnect") || strings.Contains(m, "Proxy Authentication") || strings.Contains(m, "proxy error"):
		return protocole.CauseProxy, 0
	case errors.As(err, &inconnue), errors.As(err, &nom), errors.As(err, &invalide),
		strings.Contains(m, "tls:"), strings.Contains(m, "x509:"):
		return protocole.CauseTLS, 0
	case DelaiDepasse(err):
		return protocole.CauseDelai, 0
	case errors.Is(err, syscall.ECONNREFUSED), strings.Contains(m, "refused"):
		return protocole.CauseRefus, 0
	case errors.Is(err, syscall.ENETUNREACH), errors.Is(err, syscall.EHOSTUNREACH),
		strings.Contains(m, "unreachable"):
		return protocole.CauseInjoignable, 0
	}
	return protocole.CauseReseau, 0
}
