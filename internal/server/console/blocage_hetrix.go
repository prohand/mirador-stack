// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"mirador-stack/internal/adresses"
	"mirador-stack/internal/server/flotte"
)

// Sondes de HetrixTools (supervision), jamais bloquées si la case est cochée
// (SPEC § 329). Leur liste officielle est relue chaque jour et gardée dans la
// base : elle sert encore si le téléchargement rate.

// urlHetrix : une adresse IPv4 par ligne. Figée dans le code.
const urlHetrix = "https://hetrixtools.com/resources/uptime-monitor-only-ips.txt"

const (
	cleHetrix = "flux.blocage.hetrix"
	// Une page d'erreur ou une liste vidée ne remplace pas la bonne liste ;
	// une liste énorme ne protège pas la moitié d'Internet.
	minHetrix, maxHetrix = 20, 1000
	tailleHetrix         = 64 << 10
	hetrixToutes         = 24 * time.Hour
	hetrixReessai        = time.Hour
)

// listeHetrix : la dernière bonne liste.
type listeHetrix struct {
	Le  int64        `json:"le"` // téléchargée (Unix)
	IPs []netip.Addr `json:"ips"`
}

type suiviHetrix struct {
	url    string       // tests ; défaut urlHetrix
	client *http.Client // tests

	mu     sync.Mutex
	lue    bool // liste relue dans la base
	liste  listeHetrix
	essai  time.Time // dernier essai
	erreur string    // du dernier essai (vide : réussi)
}

// etatHetrix : ce que la page montre à côté de la case.
type etatHetrix struct {
	Nb     int
	Le     int64
	Erreur string
}

// hetrix : la liste gardée (vide si elle n'a jamais été téléchargée).
func (c *Console) hetrix(ctx context.Context) (listeHetrix, error) {
	s := &c.suiviHetrix
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.lue {
		var l listeHetrix
		if _, err := lireJSONReglage(ctx, c.db, cleHetrix, &l); err != nil {
			return listeHetrix{}, err
		}
		s.liste, s.lue = l, true
	}
	return s.liste, nil
}

func (c *Console) etatHetrix(ctx context.Context) etatHetrix {
	l, err := c.hetrix(ctx)
	c.suiviHetrix.mu.Lock()
	defer c.suiviHetrix.mu.Unlock()
	e := etatHetrix{Nb: len(l.IPs), Le: l.Le, Erreur: c.suiviHetrix.erreur}
	if err != nil {
		e.Erreur = err.Error()
	}
	return e
}

// demanderHetrix : case cochée, nouvel essai dans la minute.
func (c *Console) demanderHetrix() {
	c.suiviHetrix.mu.Lock()
	c.suiviHetrix.essai = time.Time{}
	c.suiviHetrix.mu.Unlock()
}

// BoucleHetrix : un regard par minute, un téléchargement par jour.
func (c *Console) BoucleHetrix(ctx context.Context) {
	tic := time.NewTicker(time.Minute)
	defer tic.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tic.C:
			c.tourHetrix(ctx, c.maintenant())
		}
	}
}

func (c *Console) tourHetrix(ctx context.Context, t time.Time) {
	if r := c.lireBlocage(ctx); !r.Actif || !r.Hetrix {
		return
	}
	l, err := c.hetrix(ctx)
	if err != nil {
		c.journal.Warn("HetrixTools : liste gardée illisible", "erreur", err)
		l = listeHetrix{} // retéléchargée
	}
	s := &c.suiviHetrix
	s.mu.Lock()
	// Une date future (horloge corrigée) ne bloque pas les essais.
	age, attente := t.Sub(time.Unix(l.Le, 0)), t.Sub(s.essai)
	if age >= 0 && age < hetrixToutes || attente >= 0 && attente < hetrixReessai {
		s.mu.Unlock()
		return
	}
	s.essai = t
	s.mu.Unlock()

	n, err := s.telecharger(ctx)
	if err == nil {
		n.Le = t.Unix()
		err = c.garderHetrix(ctx, n, t)
	}
	s.mu.Lock()
	s.erreur = ""
	if err != nil {
		s.erreur = err.Error()
	} else {
		s.liste, s.lue = n, true
	}
	s.mu.Unlock()
	if err != nil {
		c.journal.Warn("HetrixTools : liste des sondes pas mise à jour", "erreur", err)
		return
	}
	c.journal.Info("HetrixTools : liste des sondes mise à jour", "adresses", len(n.IPs))
	if !slices.Equal(n.IPs, l.IPs) {
		c.blocage.oublier() // liste de blocage recalculée à la prochaine lecture
	}
}

func (c *Console) garderHetrix(ctx context.Context, l listeHetrix, t time.Time) error {
	brut, err := json.Marshal(l)
	if err != nil {
		return err
	}
	_, err = c.db.ExecContext(ctx, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, ?, 'mirador')
		ON CONFLICT(cle) DO UPDATE SET valeur = excluded.valeur, modifie_le = excluded.modifie_le`, cleHetrix, string(brut), t.Unix())
	return err
}

func (s *suiviHetrix) telecharger(ctx context.Context) (listeHetrix, error) {
	url, client := s.url, s.client
	if url == "" {
		url = urlHetrix
	}
	if client == nil {
		// Ni redirection, ni adresse interne.
		d := &net.Dialer{Timeout: 10 * time.Second, Control: adresses.Controle(adresses.InterditeServeur, "interne refusée (HetrixTools)")}
		client = &http.Client{Timeout: 30 * time.Second,
			Transport:     &http.Transport{Proxy: nil, DialContext: d.DialContext, TLSHandshakeTimeout: 10 * time.Second, DisableKeepAlives: true},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return listeHetrix{}, err
	}
	req.Header.Set("User-Agent", "mirador-server")
	resp, err := client.Do(req)
	if err != nil {
		return listeHetrix{}, fmt.Errorf("téléchargement : %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return listeHetrix{}, fmt.Errorf("téléchargement : réponse %d", resp.StatusCode)
	}
	brut, err := io.ReadAll(io.LimitReader(resp.Body, tailleHetrix+1))
	if err != nil {
		return listeHetrix{}, fmt.Errorf("téléchargement : %w", err)
	}
	if len(brut) > tailleHetrix {
		return listeHetrix{}, errors.New("liste trop grosse")
	}
	ips, err := lireHetrix(string(brut))
	return listeHetrix{IPs: ips}, err
}

// lireHetrix : une adresse publique entière par ligne, sinon tout est refusé
// (jamais de réseau : un seul « 0.0.0.0/0 » protégerait tout le monde).
func lireHetrix(texte string) ([]netip.Addr, error) {
	var out []netip.Addr
	for ligne := range strings.Lines(texte) {
		ligne = strings.TrimSpace(ligne)
		if ligne == "" || strings.HasPrefix(ligne, "#") {
			continue
		}
		a, err := netip.ParseAddr(ligne)
		if err != nil || a.Zone() != "" || !a.Unmap().IsGlobalUnicast() || flotte.AdresseLocale(a.Unmap()) {
			return nil, fmt.Errorf("liste inattendue : %.40q", ligne)
		}
		out = append(out, a.Unmap())
	}
	slices.SortFunc(out, netip.Addr.Compare)
	out = slices.Compact(out)
	if len(out) < minHetrix || len(out) > maxHetrix {
		return nil, fmt.Errorf("liste inattendue : %d adresses", len(out))
	}
	return out, nil
}
