// SPDX-License-Identifier: GPL-3.0-or-later

package rapportsmail

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Lecture d'une boîte par IMAP (RFC 3501), le strict nécessaire : connexion
// chiffrée dès le départ, dossier ouvert en lecture seule (EXAMINE), messages
// lus sans les marquer (BODY.PEEK). Rien n'est modifié ni effacé, sauf si vous
// l'avez demandé (SPEC § 419) : le dossier est alors ouvert par SELECT.

const (
	delaiIMAP  = 30 * time.Second
	maxLigne   = 64 << 10
	maxListe   = 2 << 20 // numéros des messages, tous sur une ligne
	maxLignes  = 10_000
	parPassage = 500 // messages
	parDemande = 100
)

type imap struct {
	c   net.Conn
	r   *bufio.Reader
	n   int
	max int    // longueur d'une ligne
	fin string // dernière réponse finale, en majuscules
	ctx context.Context
}

// ouvrirIMAP : connexion, identification et dossier.
func ouvrirIMAP(ctx context.Context, d func(context.Context, string, string) (net.Conn, error), cfg *tls.Config, hote string, port int, compte, mdp, dossier, apres string) (i *imap, validite string, err error) {
	c, err := d(ctx, "tcp", net.JoinHostPort(hote, strconv.Itoa(port)))
	if err != nil {
		return nil, "", fmt.Errorf("serveur injoignable : %w", err)
	}
	if cfg = cfg.Clone(); cfg == nil {
		cfg = &tls.Config{MinVersion: tls.VersionTLS12}
	}
	cfg.ServerName = hote
	t := tls.Client(c, cfg)
	i = &imap{c: t, r: bufio.NewReader(t), max: maxLigne, ctx: ctx}
	defer func() {
		if err != nil {
			_ = i.c.Close()
			i = nil
		}
	}()
	i.delai()
	if err = t.HandshakeContext(ctx); err != nil {
		return i, "", fmt.Errorf("connexion chiffrée refusée : %w", err)
	}
	l, _, err := i.ligne()
	if err != nil {
		return i, "", err
	}
	if !strings.HasPrefix(l, "* OK") {
		return i, "", errors.New("ce serveur ne parle pas IMAP")
	}
	if _, err = i.commande("LOGIN", nil, compte, mdp); err != nil {
		if errors.Is(err, errNon) {
			err = errors.New("compte ou mot de passe refusé")
		}
		return i, "", err
	}
	ouvre := "EXAMINE"
	if apres != "" {
		ouvre = "SELECT"
	}
	if apres == Effacer { // sans UIDPLUS, effacer un message viderait aussi ceux que d'autres ont mis de côté
		l, err := i.commande("CAPABILITY", nil)
		if err != nil {
			return i, "", err
		}
		if !slices.Contains(strings.Fields(strings.ToUpper(strings.Join(l, " "))), "UIDPLUS") {
			return i, "", errors.New("ce serveur ne sait pas supprimer un seul message : choisir « marquer comme lus »")
		}
	}
	l2, err := i.commande(ouvre, nil, dossier)
	if errors.Is(err, errNon) {
		err = fmt.Errorf("dossier « %s » introuvable", dossier)
	}
	if err != nil {
		return i, "", err
	}
	if apres != "" && strings.Contains(i.fin, "[READ-ONLY]") {
		return i, "", errors.New("ce compte ne peut que lire ce dossier : ni marquer, ni supprimer")
	}
	for _, x := range l2 {
		if _, y, ok := strings.Cut(strings.ToUpper(x), "[UIDVALIDITY "); ok {
			validite, _, _ = strings.Cut(y, "]")
		}
	}
	if _, err := strconv.ParseUint(validite, 10, 32); err != nil {
		return i, "", errors.New("ce serveur ne numérote pas ses messages")
	}
	return i, validite, nil
}

func (i *imap) delai() {
	t := time.Now().Add(delaiIMAP)
	if d, ok := i.ctx.Deadline(); ok && d.Before(t) {
		t = d
	}
	_ = i.c.SetDeadline(t)
}

func (i *imap) fermer() {
	_, _ = i.commande("LOGOUT", nil)
	_ = i.c.Close()
}

var errNon = errors.New("refusé")

// ligne lue, avec la taille du bloc qui la suit (« {123} »), ou -1.
func (i *imap) ligne() (string, int, error) {
	var b []byte
	for {
		x, err := i.r.ReadSlice('\n')
		if b = append(b, x...); len(b) > i.max {
			return "", -1, errors.New("réponse IMAP trop longue")
		}
		if err == nil {
			break
		}
		if !errors.Is(err, bufio.ErrBufferFull) {
			return "", -1, fmt.Errorf("réponse IMAP coupée : %w", err)
		}
	}
	s := strings.TrimRight(string(b), "\r\n")
	if strings.HasSuffix(s, "}") {
		if d := strings.LastIndexByte(s, '{'); d >= 0 {
			if n, err := strconv.ParseInt(s[d+1:len(s)-1], 10, 64); err == nil && n >= 0 {
				if n > TailleMax {
					return "", -1, errors.New("message trop gros")
				}
				return s, int(n), nil
			}
		}
	}
	return s, -1, nil
}

// commande : les arguments partent en blocs, donc sans rien à échapper.
// blocs reçoit le contenu des messages.
func (i *imap) commande(nom string, blocs func([]byte), args ...string) (lignes []string, err error) {
	if err := i.ctx.Err(); err != nil {
		return nil, err
	}
	i.n++
	marque := "m" + strconv.Itoa(i.n)
	i.delai()
	envoi := marque + " " + nom
	for _, a := range args {
		if _, err := io.WriteString(i.c, envoi+" {"+strconv.Itoa(len(a))+"}\r\n"); err != nil {
			return nil, err
		}
		for {
			l, n, err := i.ligne()
			if err != nil {
				return nil, err
			}
			if strings.HasPrefix(l, "+") {
				break
			}
			if n >= 0 || !strings.HasPrefix(l, "* ") {
				return nil, errNon
			}
		}
		envoi = a
	}
	if _, err := io.WriteString(i.c, envoi+"\r\n"); err != nil {
		return nil, err
	}
	for range maxLignes {
		l, n, err := i.ligne()
		if err != nil {
			return nil, err
		}
		if n >= 0 {
			b := make([]byte, n)
			if _, err := io.ReadFull(i.r, b); err != nil {
				return nil, fmt.Errorf("réponse IMAP coupée : %w", err)
			}
			if blocs != nil {
				blocs(b)
			}
			i.delai()
		}
		if x, ok := strings.CutPrefix(l, marque+" "); ok {
			if i.fin = strings.ToUpper(x); strings.HasPrefix(i.fin, "OK") {
				return lignes, nil
			}
			return nil, errNon
		}
		lignes = append(lignes, l)
	}
	return nil, errors.New("réponse IMAP sans fin")
}

// chercher : numéros après dernier (0 : reçus depuis le jour dit), le plus
// ancien d'abord.
func (i *imap) chercher(dernier uint64, depuis time.Time) (uids []uint64, err error) {
	q := "UID SEARCH SINCE " + depuis.UTC().Format("2-Jan-2006")
	if dernier > 0 {
		q = fmt.Sprintf("UID SEARCH UID %d:*", dernier+1)
	}
	i.max = maxListe
	l, err := i.commande(q, nil)
	i.max = maxLigne
	if err != nil {
		return nil, err
	}
	for _, x := range l {
		x, ok := strings.CutPrefix(strings.ToUpper(x), "* SEARCH")
		if !ok {
			continue
		}
		for _, m := range strings.Fields(x) {
			// « N:* » rend toujours le dernier message, même déjà lu.
			if n, err := strconv.ParseUint(m, 10, 32); err == nil && n > dernier {
				uids = append(uids, n)
			}
		}
	}
	return uids, nil
}

// tailles en octets, par numéro.
func (i *imap) tailles(uids []uint64) (map[uint64]int64, error) {
	out := map[uint64]int64{}
	for len(uids) > 0 {
		n := min(len(uids), parDemande)
		var q []string
		for _, u := range uids[:n] {
			q = append(q, strconv.FormatUint(u, 10))
		}
		uids = uids[n:]
		l, err := i.commande("UID FETCH "+strings.Join(q, ",")+" (UID RFC822.SIZE)", nil)
		if err != nil {
			return nil, err
		}
		for _, x := range l {
			f := strings.FieldsFunc(strings.ToUpper(x), func(r rune) bool { return r == ' ' || r == '(' || r == ')' })
			var u, t uint64
			for k := range len(f) - 1 {
				switch f[k] {
				case "UID":
					u, _ = strconv.ParseUint(f[k+1], 10, 32)
				case "RFC822.SIZE":
					t, _ = strconv.ParseUint(f[k+1], 10, 40)
				}
			}
			if u > 0 {
				out[u] = int64(t) // #nosec G115 -- 40 bits
			}
		}
	}
	return out, nil
}

func (i *imap) message(uid uint64) (b []byte, err error) {
	_, err = i.commande(fmt.Sprintf("UID FETCH %d (UID BODY.PEEK[])", uid), func(x []byte) {
		if len(x) > len(b) {
			b = x
		}
	})
	return b, err
}

// marquerLu et effacer : un seul message, par son numéro.
func (i *imap) marquerLu(uid uint64) error {
	_, err := i.commande(fmt.Sprintf(`UID STORE %d +FLAGS.SILENT (\Seen)`, uid), nil)
	return err
}

func (i *imap) effacer(uid uint64) error {
	if _, err := i.commande(fmt.Sprintf(`UID STORE %d +FLAGS.SILENT (\Deleted)`, uid), nil); err != nil {
		return err
	}
	_, err := i.commande(fmt.Sprintf("UID EXPUNGE %d", uid), nil)
	return err
}
