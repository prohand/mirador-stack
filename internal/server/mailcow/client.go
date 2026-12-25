// SPDX-License-Identifier: GPL-3.0-or-later

// Package mailcow lit un serveur de messagerie mailcow par son API, avec une
// clé en lecture seule (SPEC § 375) : messages passés, file d'attente,
// quarantaine, adresses bloquées, conteneurs, boîtes.
//
// Seules des lectures (GET) sont faites ; le contenu des mails n'est jamais
// demandé.
package mailcow

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/adresses"
)

const (
	tailleMax = 32 << 20
	delai     = 30 * time.Second
)

// Client : une adresse et sa clé.
type Client struct {
	base string
	cle  string
	http *http.Client
}

// Adresse vérifie et range l'adresse de l'interface mailcow.
func Adresse(s string) (string, error) {
	s = strings.TrimSpace(s)
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || len(s) > 200 {
		return "", errors.New("adresse de mailcow attendue : https://mail.example.org")
	}
	return "https://" + strings.ToLower(u.Host), nil
}

// clientHTTP : certificat vérifié, ni redirection (la clé partirait
// ailleurs), ni proxy, ni adresse interne.
func clientHTTP() *http.Client {
	d := &net.Dialer{Timeout: 10 * time.Second, Control: adresses.Controle(adresses.InterditeServeur, "interne refusée (mailcow)")}
	return &http.Client{Timeout: delai,
		Transport: &http.Transport{Proxy: nil, DialContext: d.DialContext, TLSHandshakeTimeout: 10 * time.Second,
			MaxIdleConns: 1, IdleConnTimeout: 90 * time.Second, ForceAttemptHTTP2: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// NouveauClient : h nil en vrai.
func NouveauClient(adresse, cle string, h *http.Client) *Client {
	if h == nil {
		h = clientHTTP()
	}
	return &Client{base: adresse, cle: cle, http: h}
}

// lire : GET /api/v1/get/<chemin>. Une liste vide arrive sous la forme « {} ».
func (c *Client) lire(ctx context.Context, chemin string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/api/v1/get/"+chemin, nil)
	if err != nil {
		return err
	}
	req.Header.Set("X-API-Key", c.cle)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "mirador-server")
	rep, err := c.http.Do(req)
	if err != nil {
		var u *url.Error
		if errors.As(err, &u) {
			err = u.Err // sans l'adresse complète
		}
		return fmt.Errorf("mailcow injoignable : %w", err)
	}
	defer rep.Body.Close()
	brut, err := io.ReadAll(io.LimitReader(rep.Body, tailleMax+1))
	if err != nil {
		return fmt.Errorf("mailcow : lecture coupée : %w", err)
	}
	if len(brut) > tailleMax {
		return errors.New("mailcow : réponse trop grosse")
	}
	brut = bytes.TrimSpace(brut)
	objet := len(brut) > 0 && brut[0] == '{'
	if objet {
		var e struct {
			Type string `json:"type"`
			Msg  any    `json:"msg"`
		}
		if json.Unmarshal(brut, &e) == nil && e.Type == "error" {
			return fmt.Errorf("mailcow refuse : %s", nettoyer(fmt.Sprint(e.Msg), 200))
		}
	}
	switch {
	case rep.StatusCode == http.StatusUnauthorized, rep.StatusCode == http.StatusForbidden:
		return errors.New("mailcow refuse la clé, ou l'adresse du serveur mirador n'est pas dans la liste autorisée de l'API")
	case rep.StatusCode != http.StatusOK:
		return fmt.Errorf("mailcow : réponse %d", rep.StatusCode)
	case string(brut) == "{}" || string(brut) == "null":
		return nil // rien
	}
	if err := json.Unmarshal(brut, v); err != nil {
		return errors.New("mailcow : réponse illisible (est-ce bien l'adresse de son interface ?)")
	}
	return nil
}

// Version : sert aussi d'essai du réglage.
func (c *Client) Version(ctx context.Context) (string, error) {
	var v struct {
		Version string `json:"version"`
	}
	err := c.lire(ctx, "status/version", &v)
	if err == nil && v.Version == "" {
		err = errors.New("mailcow : version absente de la réponse (est-ce bien l'adresse de son interface ?)")
	}
	return nettoyer(v.Version, 40), err
}

// nombre : mailcow écrit ses nombres tantôt nus, tantôt entre guillemets,
// tantôt « - ».
type nombre float64

func (n *nombre) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `" `)
	switch s {
	case "true":
		*n = 1
		return nil
	case "false", "null":
		*n = 0
		return nil
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || f != f || f > 1e18 || f < -1e18 {
		f = 0
	}
	*n = nombre(f)
	return nil
}

// nettoyer : textes venus de mails d'inconnus. Une ligne, sans caractère de
// commande ni de changement de sens d'écriture, coupée à n caractères.
func nettoyer(s string, n int) string {
	s = strings.ToValidUTF8(s, "�")
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '\t' || r == '\n' || r == '\r':
			return ' '
		case r < ' ' || r == 0x7f || r >= 0x80 && r < 0xa0,
			r >= 0x200b && r <= 0x200f, r >= 0x2028 && r <= 0x202e, r >= 0x2066 && r <= 0x2069, r == 0xfeff:
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}
