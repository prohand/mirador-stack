// SPDX-License-Identifier: GPL-3.0-or-later

package messagerie

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"

	"mirador-stack/internal/server/secrets"
)

// Actions sur le serveur de messagerie (SPEC § 380), à la demande d'un
// administrateur seulement : jamais d'elles-mêmes. Éteintes tant qu'une
// deuxième clé, d'écriture, n'est pas saisie.

// Actions possibles.
const (
	QLiberer    = "q-liberer"
	QLegitime   = "q-legitime"   // libérer et apprendre : pas un indésirable
	QSpam       = "q-spam"       // apprendre : indésirable, et effacer
	QEffacer    = "q-effacer"    //
	FRelancer   = "f-relancer"   //
	FRetenir    = "f-retenir"    //
	FReprendre  = "f-reprendre"  // après « retenir »
	FEffacer    = "f-effacer"    //
	FTout       = "f-tout"       // relancer toute la file
	Bloquer     = "bloquer"      // une adresse ou un réseau
	Debloquer   = "debloquer"    //
	BoiteCouper = "boite-couper" // plus d'envoi pour cette boîte
	BoiteRendre = "boite-rendre" //
)

const maxCibles = 100

// actionsStalwart : pas de quarantaine, et rien à retenir. Couper une boîte
// n'est pas proposé : Stalwart n'accepte de changer les droits d'un compte que
// d'une clé qui les a tous, donc capable de lire toutes les boîtes.
var actionsStalwart = []string{FRelancer, FEffacer, FTout, Bloquer, Debloquer}
var actionsMailcow = append([]string{QLiberer, QLegitime, QSpam, QEffacer, FRetenir, FReprendre, BoiteCouper, BoiteRendre}, actionsStalwart...)

// Peut : ce genre de serveur sait faire cette action.
func Peut(genre, action string) bool {
	if genre == Stalwart {
		return slices.Contains(actionsStalwart, action)
	}
	return slices.Contains(actionsMailcow, action)
}

// ErrSansCle : actions éteintes.
var ErrSansCle = errors.New("actions éteintes : saisir la clé d'écriture dans les réglages de la messagerie")

// ReseauABloquer : une adresse, ou un réseau pas trop large. Ni privé, ni local.
func ReseauABloquer(s string) (netip.Prefix, error) {
	s = strings.TrimSpace(s)
	p, err := netip.ParsePrefix(s)
	if err != nil {
		a, err := netip.ParseAddr(s)
		if err != nil || a.Zone() != "" {
			return p, errors.New("adresse IP attendue")
		}
		a = a.Unmap()
		p = netip.PrefixFrom(a, a.BitLen())
	}
	p = p.Masked()
	a := p.Addr()
	switch {
	case a.Is4In6() || a.IsUnspecified() || a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() || a.IsMulticast():
		return p, errors.New("adresse interne ou réservée : pas bloquée")
	case a.Is4() && p.Bits() < 16 || a.Is6() && p.Bits() < 32:
		return p, errors.New("réseau trop large : /16 au plus (/32 en IPv6)")
	}
	return p, nil
}

// Agir : l'action, puis l'état relu. cibles : numéros montrés par la page.
func (s *Suivi) Agir(ctx context.Context, action string, cibles []string) error {
	r, err := LireReglage(ctx, s.Reglages, s.ID)
	if err != nil {
		return err
	}
	if r.CleAction == "" {
		return ErrSansCle
	}
	if !Peut(r.Genre, action) {
		return errors.New("action inconnue pour ce serveur")
	}
	if action != FTout && len(cibles) == 0 {
		return errors.New("rien de choisi")
	}
	if len(cibles) > maxCibles {
		return fmt.Errorf("%d à la fois au plus", maxCibles)
	}
	cle, err := secrets.Dechiffrer(s.Cle, UsageAction(s.ID), r.CleAction)
	if err != nil {
		return errors.New("clé d'écriture illisible : la saisir à nouveau")
	}
	if cibles, err = s.verifierCibles(action, cibles); err != nil {
		return err
	}
	if r.Genre == Stalwart {
		err = agirStalwart(ctx, NouveauJMAP(r.Adresse, cle, s.HTTP), action, cibles, s.Etat())
	} else {
		err = agirMailcow(ctx, NouveauClient(r.Adresse, cle, s.HTTP), action, cibles)
	}
	s.relire(ctx, r, action)
	if err == nil && action == Debloquer { // mailcow la montre encore quelques secondes
		s.poser(func(e *Etat) {
			e.Bannis = slices.DeleteFunc(slices.Clone(e.Bannis), func(b Banni) bool { return slices.Contains(cibles, b.Reseau) })
		})
	}
	return err
}

// verifierCibles : seulement ce que la dernière lecture a montré.
func (s *Suivi) verifierCibles(action string, cibles []string) ([]string, error) {
	e := s.Etat()
	var connu func(string) bool
	switch {
	case action == FTout:
		return nil, nil
	case action == Bloquer:
		var out []string
		for _, c := range cibles {
			p, err := ReseauABloquer(c)
			if err != nil {
				return nil, fmt.Errorf("%s : %w", nettoyer(c, 50), err)
			}
			out = append(out, p.String())
		}
		return out, nil
	case strings.HasPrefix(action, "q-"):
		connu = func(c string) bool {
			return slices.ContainsFunc(e.Quarant, func(x EnQuarantaine) bool { return x.ID == c })
		}
	case strings.HasPrefix(action, "f-"):
		connu = func(c string) bool { return slices.ContainsFunc(e.File, func(x EnFile) bool { return x.Qid == c }) }
	case action == Debloquer:
		connu = func(c string) bool { return slices.ContainsFunc(e.Bannis, func(x Banni) bool { return x.Reseau == c }) }
	default:
		connu = func(c string) bool {
			return slices.ContainsFunc(e.Boites, func(x Boite) bool { return x.Adresse == c })
		}
	}
	for _, c := range cibles {
		if c == "" || !connu(c) {
			return nil, errors.New("la liste a changé entre-temps : recharger la page")
		}
	}
	return cibles, nil
}

// relire : ce que l'action a changé, sans attendre la minute suivante.
func (s *Suivi) relire(ctx context.Context, r Reglage, action string) {
	if !s.prendreTour(ctx) { // lecture lente en cours : la suivante le dira
		return
	}
	defer s.tour.Unlock()
	if s.client == nil || s.cleClient != r.Cle { // pas encore lu
		return
	}
	var f func(context.Context) error
	st := r.Genre == Stalwart
	switch {
	case strings.HasPrefix(action, "q-"):
		f = func(ctx context.Context) error { return s.lireQuarantaine(ctx, r.SansSujet) }
	case strings.HasPrefix(action, "f-"):
		if f = s.lireFile; st {
			f = s.lireFileStalwart
		}
	case strings.HasPrefix(action, "boite-"):
		if f = s.lireBoites; st {
			f = s.lireBoitesStalwart
		}
	default:
		if f = s.lireBannis; st {
			f = s.lireBannisStalwart
		}
	}
	if err := f(ctx); err != nil {
		s.Journal.Debug("messagerie : relecture après une action", "erreur", err)
	}
}

// --- mailcow -------------------------------------------------------------------

func agirMailcow(ctx context.Context, c *Client, action string, cibles []string) error {
	attr := func(cle, valeur string) map[string]any {
		return map[string]any{"items": cibles, "attr": map[string]string{cle: valeur}}
	}
	switch action {
	case QLiberer:
		return c.ecrire(ctx, "edit/qitem", attr("action", "release"))
	case QLegitime:
		return c.ecrire(ctx, "edit/qitem", attr("action", "learnham"))
	case QSpam:
		return c.ecrire(ctx, "edit/qitem", attr("action", "learnspam"))
	case QEffacer:
		return c.ecrire(ctx, "delete/qitem", cibles)
	case FRelancer:
		return c.ecrire(ctx, "edit/mailq", attr("action", "deliver"))
	case FRetenir:
		return c.ecrire(ctx, "edit/mailq", attr("action", "hold"))
	case FReprendre:
		return c.ecrire(ctx, "edit/mailq", attr("action", "unhold"))
	case FEffacer:
		return c.ecrire(ctx, "delete/mailq", cibles)
	case FTout:
		return c.ecrire(ctx, "edit/mailq", map[string]any{"items": []string{"all"}, "attr": map[string]string{"action": "flush"}})
	case Bloquer:
		return c.ecrire(ctx, "edit/fail2ban", attr("action", "blacklist"))
	case Debloquer:
		return c.debloquer(ctx, cibles)
	case BoiteCouper:
		return c.ecrire(ctx, "edit/mailbox", attr("smtp_access", "0"))
	case BoiteRendre:
		return c.ecrire(ctx, "edit/mailbox", attr("smtp_access", "1"))
	}
	return errors.New("action inconnue")
}

// debloquer : lève un blocage passager, et retire de la liste noire. Pour cette
// liste, mailcow remplace tous ses réglages d'un coup : ils lui sont rendus tels
// qu'ils viennent d'être lus, sans les adresses choisies.
func (c *Client) debloquer(ctx context.Context, cibles []string) error {
	var r map[string]json.RawMessage
	if err := c.lire(ctx, "fail2ban", &r); err != nil {
		return err
	}
	avant := strings.Fields(texte(r["blacklist"]))
	garde := slices.DeleteFunc(slices.Clone(avant), func(x string) bool { return slices.Contains(cibles, seule(x)) })
	if len(garde) < len(avant) {
		attr := map[string]any{"whitelist": strings.Join(strings.Fields(texte(r["whitelist"])), "\n"), "blacklist": strings.Join(garde, "\n")}
		for _, k := range []string{"ban_time", "max_ban_time", "max_attempts", "retry_window", "netban_ipv4", "netban_ipv6"} {
			if len(r[k]) == 0 {
				return fmt.Errorf("mailcow : réglage « %s » absent, rien n'est changé", k)
			}
			attr[k] = r[k]
		}
		for _, k := range []string{"ban_time_increment", "manage_external"} {
			attr[k] = "0"
			if v := texte(r[k]); v == "true" || v == "1" {
				attr[k] = "1"
			}
		}
		if err := c.ecrire(ctx, "edit/fail2ban", map[string]any{"items": []string{"none"}, "attr": attr}); err != nil {
			return err
		}
	}
	reseaux := make([]string, len(cibles)) // « /32 » compris, comme dans sa liste
	for i, x := range cibles {
		reseaux[i] = x
		if a, err := netip.ParseAddr(x); err == nil {
			reseaux[i] = netip.PrefixFrom(a, a.BitLen()).String()
		}
	}
	return c.ecrire(ctx, "edit/fail2ban", map[string]any{"items": reseaux, "attr": map[string]string{"action": "unban"}})
}

// ecrire : POST /api/v1/<chemin>. mailcow répond 200 même en cas d'échec : une
// liste de résultats, un par objet.
func (c *Client) ecrire(ctx context.Context, chemin string, corps any) error {
	b, err := json.Marshal(corps)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/api/v1/"+chemin, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("X-API-Key", c.cle)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "mirador-server")
	rep, err := c.http.Do(req)
	if err != nil {
		return errReseau(err)
	}
	defer rep.Body.Close()
	brut, err := io.ReadAll(io.LimitReader(rep.Body, 1<<20))
	if err != nil {
		return errReseau(err)
	}
	type resultat struct {
		Type string          `json:"type"`
		Msg  json.RawMessage `json:"msg"`
	}
	var l []resultat
	if json.Unmarshal(brut, &l) != nil {
		var un resultat
		if json.Unmarshal(brut, &un) != nil || un.Type == "" {
			return fmt.Errorf("mailcow : réponse %d illisible", rep.StatusCode)
		}
		l = []resultat{un}
	}
	reussi := false
	for _, x := range l {
		switch x.Type {
		case "success", "info":
			reussi = true
		default:
			m := messageMailcow(x.Msg)
			if strings.Contains(m, "read/write access denied") {
				m = "cette clé est en lecture seule"
			}
			return fmt.Errorf("mailcow refuse : %s", m)
		}
	}
	if !reussi {
		return errors.New("mailcow n'a rien fait")
	}
	return nil
}

// messageMailcow : un texte, ou un code suivi de ses valeurs.
func messageMailcow(b json.RawMessage) string {
	var l []any
	if json.Unmarshal(b, &l) == nil {
		var p []string
		for _, x := range l {
			p = append(p, fmt.Sprint(x))
		}
		return nettoyer(strings.Join(p, " "), 200)
	}
	return nettoyer(texte(b), 200)
}

// PeutEcrire : essai de la clé d'écriture, sans rien changer : relâcher un
// message de quarantaine qui n'existe pas est refusé après la clé.
func (c *Client) PeutEcrire(ctx context.Context) error {
	err := c.ecrire(ctx, "edit/qitem", map[string]any{"items": []string{"0"}, "attr": map[string]string{"action": "release"}})
	if err != nil && (strings.Contains(err.Error(), "lecture seule") || strings.Contains(err.Error(), "authentication") || strings.Contains(err.Error(), "api access denied") || strings.Contains(err.Error(), "injoignable")) {
		return err
	}
	return nil
}

// --- Stalwart ------------------------------------------------------------------

func agirStalwart(ctx context.Context, j *JMAP, action string, cibles []string, e Etat) error {
	recharger := func() error {
		return j.modifier(ctx, "Action", map[string]any{"create": map[string]any{"a": map[string]string{"@type": "ReloadBlockedIps"}}})
	}
	switch action {
	case FTout, FRelancer:
		if action == FTout {
			for _, x := range e.File[:min(len(e.File), maxFile)] {
				cibles = append(cibles, x.Qid)
			}
		}
		if len(cibles) == 0 {
			return nil
		}
		m := map[string]any{}
		for _, c := range cibles {
			m[c] = map[string]string{"nextRetry": time.Now().UTC().Format(time.RFC3339)}
		}
		return j.modifier(ctx, "QueuedMessage", map[string]any{"update": m})
	case FEffacer:
		return j.modifier(ctx, "QueuedMessage", map[string]any{"destroy": cibles})
	case Bloquer:
		m := map[string]any{}
		for i, c := range cibles {
			m[fmt.Sprint("b", i)] = map[string]string{"address": seule(c), "reason": "manual"}
		}
		if err := j.modifier(ctx, "BlockedIp", map[string]any{"create": m}); err != nil {
			return err
		}
		return recharger()
	case Debloquer:
		var ids []string
		for _, b := range e.Bannis {
			if slices.Contains(cibles, b.Reseau) && b.ID != "" {
				ids = append(ids, b.ID)
			}
		}
		if err := j.modifier(ctx, "BlockedIp", map[string]any{"destroy": ids}); err != nil {
			return err
		}
		return recharger()
	}
	return errors.New("action inconnue")
}

// PeutEcrire : droits de la clé d'écriture.
func (j *JMAP) PeutEcrire(ctx context.Context) error {
	droits, _, err := j.compte(ctx)
	if err != nil {
		return err
	}
	var manque []string
	for _, d := range DroitsAction {
		if !slices.Contains(droits, d) {
			manque = append(manque, d)
		}
	}
	if len(manque) > 0 {
		return fmt.Errorf("droits manquants pour la clé d'écriture : %s", strings.Join(manque, ", "))
	}
	return nil
}

// EssayerAction : clé d'écriture saisie, avant de l'enregistrer.
func (p *Parc) EssayerAction(ctx context.Context, r Reglage, cle string) error {
	if r.Genre == Stalwart {
		return NouveauJMAP(r.Adresse, cle, p.HTTP).PeutEcrire(ctx)
	}
	return NouveauClient(r.Adresse, cle, p.HTTP).PeutEcrire(ctx)
}
