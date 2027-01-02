// SPDX-License-Identifier: GPL-3.0-or-later

// Package dnspublic lit une fois par jour, dans le DNS public :
//   - si une de vos adresses publiques est sur une liste noire (SPEC § 372) ;
//   - si vos domaines sont protégés contre les faux mails : SPF, DKIM et
//     DMARC (§ 373), et si leur livraison l'est (§ 378) ;
//   - quels serveurs DNS répondent pour eux : s'ils changent sans vous, le
//     domaine est peut-être volé (§ 394), et quelles autorités ont le droit
//     de créer un certificat (CAA, § 403) ;
//   - l'adresse de chaque site (§ 470) ;
//   - vos serveurs de messagerie : nom inverse et certificats (§ 475).
//
// Seules les adresses et les domaines écrits par un administrateur (ou
// déclarés sur son serveur de messagerie) sont demandés. Lecture seule.
package dnspublic

import (
	"context"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/idna"
	"golang.org/x/net/publicsuffix"

	"mirador-stack/internal/gardien"
	"mirador-stack/internal/server/heuresure"
)

const (
	MaxDomaines = 50

	cleReglage  = "dns_public.domaines"
	cleResultat = "dns_public.resultats"

	rythme    = 24 * time.Hour
	entreDeux = time.Minute
	// Une question perdue ou un premier serveur DNS en panne : le système
	// attend 5 s puis essaie le suivant. 5 s en tout ne le permettait pas.
	delaiDNS = 15 * time.Second
	// Sans réponse : la dernière réponse compte encore une semaine, et la
	// question est reposée au bout d'une heure.
	gardeReponse        = 7 * 24 * time.Hour
	apresSilence        = time.Hour
	domainesEnMemeTemps = 5
)

// Metrique : adresse présente sur une liste noire, pour l'alerte.
const Metrique = "mirador_cyber_adresse_listee"

// Resolveur : *net.Resolver en vrai.
type Resolveur interface {
	LookupHost(ctx context.Context, nom string) ([]string, error)
	LookupTXT(ctx context.Context, nom string) ([]string, error)
	LookupMX(ctx context.Context, nom string) ([]*net.MX, error)
	LookupNS(ctx context.Context, nom string) ([]*net.NS, error)
	LookupSRV(ctx context.Context, service, proto, nom string) (string, []*net.SRV, error)
}

// Cle : clé DKIM connue par ailleurs (serveur de messagerie).
type Cle struct{ Selecteur, Publique string }

// Resultats : dernier passage.
type Resultats struct {
	Le       int64              `json:"le"`
	Adresses map[string]Adresse `json:"adresses,omitempty"`
	Domaines map[string]Domaine `json:"domaines,omitempty"`
	Muettes  []string           `json:"muettes,omitempty"` // listes qui ne nous répondent pas
	// Serveurs : vos serveurs de messagerie, vus d'Internet.
	Serveurs map[string]ServeurMail `json:"serveurs,omitempty"`
	// Envoi : nom inverse des adresses qui envoient vos mails, d'après les
	// rapports DMARC, quand ce ne sont pas celles de Serveurs (SPEC § 480).
	Envoi map[string]Point `json:"envoi,omitempty"`
	// Incomplet : le DNS n'a pas tout dit, à refaire sans attendre demain.
	Incomplet bool `json:"incomplet,omitempty"`
	// Edition des vérifications : la précédente est refaite sans attendre.
	Edition int `json:"edition,omitempty"`
}

const edition = 8

// Suivi : la boucle.
type Suivi struct {
	DB      *sql.DB
	Journal *slog.Logger
	DNS     Resolveur
	// Adresses : adresses publiques à chercher dans les listes noires.
	Adresses func(context.Context) ([]string, error)
	// Messagerie : domaines du serveur de messagerie et leur clé DKIM ; peut
	// être nil.
	Messagerie func(context.Context) map[string]Cle
	Question   Question     // nil : ni DANE ni DNSSEC
	Alias      Alias        // nil : pas demandé
	HTTP       *http.Client // essais
	// Noms : sous-domaines connus par ailleurs ; peut être nil.
	Noms func(context.Context) (Noms, error)
	// Serveurs : noms des serveurs réglés dans Messagerie ; peut être nil.
	Serveurs func(context.Context) []string
	Inverse  Inverse // nil : pas demandé
	// Envoi : vos adresses vues dans les rapports DMARC ; peut être nil.
	Envoi   func(context.Context) []string
	Port    Port           // nil : pas demandé
	Racines *x509.CertPool // nil : celles du système

	// ApresChange : résultats écrits, pages ouvertes à prévenir ; nil : rien.
	ApresChange func()

	mu      sync.Mutex
	reveil  chan struct{}
	reveil1 sync.Once
}

func (s *Suivi) canal() chan struct{} {
	s.reveil1.Do(func() { s.reveil = make(chan struct{}, 1) })
	return s.reveil
}

// Demander : passage dans la foulée.
func (s *Suivi) Demander() {
	select {
	case s.canal() <- struct{}{}:
	default:
	}
}

func (s *Suivi) Boucle(ctx context.Context) {
	t := time.NewTicker(10 * time.Minute)
	defer t.Stop()
	attente := time.NewTimer(3 * time.Minute) // le démarrage d'abord
	defer attente.Stop()
	for {
		force := false
		select {
		case <-ctx.Done():
			return
		case <-attente.C:
		case <-t.C:
		case <-s.canal():
			force = true
		}
		if err := s.Tour(ctx, heuresure.Maintenant(), force); err != nil && ctx.Err() == nil {
			s.Journal.Warn("listes noires et domaines", "erreur", err)
		}
	}
}

// Tour : tout est refait une fois par jour, ou dès qu'une adresse ou un
// domaine n'a pas encore été regardé.
func (s *Suivi) Tour(ctx context.Context, t time.Time, force bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var adresses []string
	if s.Adresses != nil {
		var err error
		if adresses, err = s.Adresses(ctx); err != nil {
			return err
		}
	}
	domaines, cles, err := s.Domaines(ctx)
	if err != nil {
		return err
	}
	avant, err := Lire(ctx, s.DB)
	if err != nil {
		return err
	}
	var regles []string
	if s.Serveurs != nil {
		regles = s.Serveurs(ctx)
	}
	if len(adresses) == 0 && len(domaines) == 0 && len(regles) == 0 {
		if avant.Le == 0 {
			return nil
		}
		return s.noter(ctx, Resultats{}, t)
	}
	age := t.Sub(time.Unix(avant.Le, 0))
	nouveau := avant.Edition != edition || slices.ContainsFunc(adresses, func(a string) bool { _, vu := avant.Adresses[a]; return !vu }) ||
		slices.ContainsFunc(domaines, func(d string) bool { _, vu := avant.Domaines[d]; return !vu }) ||
		slices.ContainsFunc(regles, func(n string) bool { return !avant.Serveurs[n].Regle })
	retire := len(adresses) != len(avant.Adresses) || len(domaines) != len(avant.Domaines)
	for n, x := range avant.Serveurs {
		retire = retire || x.Regle && !slices.Contains(regles, n)
	}
	rythme := rythme
	if avant.Incomplet {
		rythme = apresSilence
	}
	if age >= 0 && (age < entreDeux && !nouveau && !retire || !force && !nouveau && !retire && age < rythme) {
		return nil
	}
	var noms Noms
	if s.Noms != nil {
		if noms, err = s.Noms(ctx); err != nil {
			return err
		}
	}
	hotes := repartir(domaines, noms)
	r := Resultats{Le: t.Unix(), Edition: edition, Domaines: map[string]Domaine{}}
	r.Adresses, r.Muettes = s.listesNoires(ctx, adresses, avant.Adresses, t)
	r.Incomplet = len(adresses) > 0 && len(r.Muettes) == len(ListesNoires)
	var mu sync.Mutex
	var wg sync.WaitGroup
	places := make(chan struct{}, domainesEnMemeTemps)
	for _, d := range domaines {
		places <- struct{}{}
		wg.Go(func() {
			defer func() { <-places }()
			defer gardien.Rattraper("DNS public")
			lu := s.domaine(ctx, d, cles[d], avant.Domaines[d], t)
			panne := lu.SPF.Texte == pasDeReponse && lu.DMARC.Texte == pasDeReponse
			x, muet := lu.garder(avant.Domaines[d], t)
			var changes []Changement
			x.Hotes, changes, x.EnTrop = s.hotes(ctx, hotes[d], avant.Domaines[d], panne, t)
			x.Changements = borner(append(x.Changements, changes...))
			mu.Lock()
			defer mu.Unlock()
			r.Domaines[d] = x
			r.Incomplet = r.Incomplet || muet
		})
	}
	wg.Wait()
	var annonces []string // serveurs de réception des domaines de la messagerie
	for d := range cles {
		for _, m := range strings.Split(r.Domaines[d].Releve["MX"], ", ") {
			if m != "" && !strings.Contains(m, " ") && !slices.Contains(annonces, m) {
				annonces = append(annonces, m)
			}
		}
	}
	slices.Sort(annonces)
	var muet bool
	r.Serveurs, muet = s.serveursMail(ctx, regles, annonces, adresses, avant.Serveurs, t)
	r.Incomplet = r.Incomplet || muet
	if len(regles) > 0 {
		r.Envoi, muet = s.envoi(ctx, r.Serveurs, avant.Envoi, t)
		r.Incomplet = r.Incomplet || muet
		for d := range cles {
			x := r.Domaines[d]
			x.Autoconfig, x.Autodiscover, muet = s.reglageAuto(ctx, d, x, avant.Domaines[d], r.Serveurs, t)
			r.Domaines[d], r.Incomplet = x, r.Incomplet || muet
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return s.noter(ctx, r, t)
}

func (s *Suivi) noter(ctx context.Context, r Resultats, t time.Time) error {
	err := ecrire(ctx, s.DB, r, t)
	if err == nil && s.ApresChange != nil {
		s.ApresChange()
	}
	return err
}

// Domaines : écrits par l'administrateur, et ceux du serveur de messagerie.
func (s *Suivi) Domaines(ctx context.Context) ([]string, map[string]Cle, error) {
	l, err := LireDomaines(ctx, s.DB)
	if err != nil {
		return nil, nil, err
	}
	var cles map[string]Cle
	if s.Messagerie != nil {
		cles = s.Messagerie(ctx)
	}
	for d := range cles {
		if !slices.Contains(l, d) {
			l = append(l, d)
		}
	}
	slices.Sort(l)
	if len(l) > 2*MaxDomaines {
		// Les domaines coupés n'ont pas de clé non plus : sinon Tour croyait à
		// un changement à chaque passage, et relisait tout le DNS.
		l = l[:2*MaxDomaines]
		gardes := make(map[string]Cle, len(l))
		for _, d := range l {
			if k, ok := cles[d]; ok {
				gardes[d] = k
			}
		}
		cles = gardes
	}
	return l, cles, nil
}

// absent : le nom n'existe pas (à ne pas confondre avec un DNS en panne).
func absent(err error) bool {
	var e *net.DNSError
	return errors.As(err, &e) && e.IsNotFound
}

func (s *Suivi) txt(ctx context.Context, nom string) ([]string, error) {
	ctx, fin := context.WithTimeout(ctx, delaiDNS)
	defer fin()
	l, err := s.DNS.LookupTXT(ctx, nom+".") // nom complet : jamais de domaine ajouté
	if absent(err) {
		return nil, nil
	}
	return l, err
}

// --- Réglage et résultats ----------------------------------------------------

// CleReglage : pour l'écriture auditée faite par l'interface.
func CleReglage() string { return cleReglage }

// LireDomaines : ceux écrits par l'administrateur.
func LireDomaines(ctx context.Context, db *sql.DB) (l []string, err error) {
	return l, lireJSON(ctx, db, cleReglage, &l)
}

// Lire : dernier passage.
func Lire(ctx context.Context, db *sql.DB) (r Resultats, err error) {
	return r, lireJSON(ctx, db, cleResultat, &r)
}

func lireJSON(ctx context.Context, db *sql.DB, cle string, v any) error {
	var brut string
	err := db.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, cle).Scan(&brut)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(brut), v)
}

func ecrire(ctx context.Context, db *sql.DB, r Resultats, t time.Time) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, ?, 'mirador')
		ON CONFLICT(cle) DO UPDATE SET valeur = excluded.valeur, modifie_le = excluded.modifie_le`, cleResultat, string(b), t.Unix())
	return err
}

// Valider : noms de domaine écrits par l'administrateur.
func Valider(mots []string) ([]string, error) {
	out := []string{}
	for _, m := range mots {
		d, err := idna.Lookup.ToASCII(strings.ToLower(strings.TrimSuffix(strings.TrimPrefix(m, "@"), ".")))
		if err == nil {
			_, err = publicsuffix.EffectiveTLDPlusOne(d)
		}
		if _, icann := publicsuffix.PublicSuffix(d); err != nil || !icann || net.ParseIP(d) != nil || len(d) > 253 {
			return nil, errors.New("pas un nom de domaine public : " + couper(m, 60))
		}
		if !slices.Contains(out, d) {
			out = append(out, d)
		}
	}
	if len(out) > MaxDomaines {
		return nil, errors.New("cinquante domaines au plus")
	}
	slices.Sort(out)
	return out, nil
}

func couper(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
