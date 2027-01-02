// SPDX-License-Identifier: GPL-3.0-or-later

// Package malveillants : listes publiques d'adresses connues pour attaquer
// (SPEC § 356). Téléchargées une fois par jour si le réglage est coché, puis
// comparées ici : aucune adresse de l'utilisateur n'est envoyée.
package malveillants

import (
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"mirador-stack/internal/server/heuresure"
)

// Source : une liste publique.
type Source struct {
	Cle, Nom, URL string
	URL6          string // seconde partie (IPv6), vide si aucune
	JSON          bool   // une ligne JSON par plage (Spamhaus)
	// Sortie : une machine n'a rien à faire vers ces adresses (serveurs de
	// commande, réseaux de criminels). Les autres listes sont celles
	// d'attaquants, souvent des machines piratées qui servent aussi un site.
	Sortie bool
	Mini   int // moins de lignes : liste refusée (page d'erreur)
}

// Sources : usage gratuit, sans compte. L'ordre fixe le bit de chacune.
var Sources = []Source{
	{Cle: "drop", Nom: "Spamhaus DROP", URL: "https://www.spamhaus.org/drop/drop_v4.json", URL6: "https://www.spamhaus.org/drop/drop_v6.json", JSON: true, Sortie: true, Mini: 100},
	{Cle: "feodo", Nom: "Feodo Tracker", URL: "https://feodotracker.abuse.ch/downloads/ipblocklist.txt", Sortie: true},
	{Cle: "blocklist", Nom: "blocklist.de", URL: "https://lists.blocklist.de/lists/all.txt", Mini: 100},
	{Cle: "cins", Nom: "CINS Army", URL: "https://cinsscore.com/list/ci-badguys.txt", Mini: 100},
	{Cle: "et", Nom: "Emerging Threats", URL: "https://rules.emergingthreats.net/blockrules/compromised-ips.txt", Mini: 10},
}

const (
	relire      = 24 * time.Hour
	relireEchec = 6 * time.Hour
	tailleMax   = 8 << 20
	lignesMax   = 200_000 // par liste
	delaiListe  = 60 * time.Second
)

// Liste : les listes sur disque et leur copie en mémoire.
type Liste struct {
	Dossier string
	Client  *http.Client
	Journal *slog.Logger
	Sources []Source // tests ; vide : Sources

	mu      sync.RWMutex
	table   *table
	etats   map[string]EtatSource
	essaiLe time.Time
	force   bool
	// coupes : nombre de Supprimer. Un téléchargement commencé avant (il
	// peut durer) ne note rien et ne repose pas son fichier.
	coupes int
}

// errCoupee : réglage décoché pendant un téléchargement.
var errCoupee = errors.New("listes coupées pendant le téléchargement")

// EtatSource : page Fonctions.
type EtatSource struct {
	Nom    string
	N      int
	LueLe  time.Time
	Erreur string
}

type seule4 struct {
	ip     uint32
	masque uint8
}

type seule6 struct {
	ip     netip.Addr
	masque uint8
}

// table : adresses seules triées (5 octets utiles chacune) et plages. Une
// plage n'en contient pas une autre dans une même liste ; elles sont peu
// nombreuses (1 700) : recherche par longueur de préfixe.
type table struct {
	v4      []seule4
	v6      []seule6
	plages  map[netip.Prefix]uint8
	tailles []int // longueurs de préfixe présentes ; IPv6 : 1000 + longueur
}

func (l *Liste) sources() []Source {
	if l.Sources != nil {
		return l.Sources
	}
	return Sources
}

func (l *Liste) chemin(s Source) string {
	return filepath.Join(l.Dossier, "malveillants-"+s.Cle+".txt")
}

// Chercher : noms des listes qui connaissent cette adresse ; sortie : l'une
// d'elles interdit aussi de s'y connecter.
func (l *Liste) Chercher(a netip.Addr) (noms []string, sortie bool) {
	if l == nil {
		return nil, false
	}
	l.mu.RLock()
	t := l.table
	l.mu.RUnlock()
	if t == nil {
		return nil, false
	}
	m := t.masque(a.Unmap().WithZone(""))
	for i, s := range l.sources() {
		if m&(1<<i) != 0 {
			noms = append(noms, s.Nom)
			sortie = sortie || s.Sortie
		}
	}
	return noms, sortie
}

func (t *table) masque(a netip.Addr) (m uint8) {
	if !a.IsValid() {
		return 0
	}
	base := 1000
	if a.Is4() {
		base = 0
		b := a.As4()
		if i, ok := slices.BinarySearchFunc(t.v4, binary.BigEndian.Uint32(b[:]), func(x seule4, v uint32) int { return cmp.Compare(x.ip, v) }); ok {
			m = t.v4[i].masque
		}
	} else if i, ok := slices.BinarySearchFunc(t.v6, a, func(x seule6, v netip.Addr) int { return x.ip.Compare(v) }); ok {
		m = t.v6[i].masque
	}
	for _, n := range t.tailles {
		if n >= 1000 == (base == 1000) {
			if p, err := a.Prefix(n - base); err == nil {
				m |= t.plages[p]
			}
		}
	}
	return m
}

// Actives : listes en mémoire.
func (l *Liste) Actives() bool {
	if l == nil {
		return false
	}
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.table != nil
}

// Etats : une ligne par liste.
func (l *Liste) Etats() []EtatSource {
	l.mu.RLock()
	defer l.mu.RUnlock()
	var out []EtatSource
	for _, s := range l.sources() {
		e := l.etats[s.Cle]
		e.Nom = s.Nom
		out = append(out, e)
	}
	return out
}

// Demander : téléchargement dans la minute.
func (l *Liste) Demander() {
	l.mu.Lock()
	l.force = true
	l.mu.Unlock()
}

// Supprimer : réglage décoché.
func (l *Liste) Supprimer() {
	l.mu.Lock()
	l.table, l.etats, l.essaiLe = nil, nil, time.Time{}
	l.coupes++
	l.mu.Unlock()
	for _, s := range l.sources() {
		if err := os.Remove(l.chemin(s)); err != nil && !errors.Is(err, os.ErrNotExist) {
			l.Journal.Warn("listes d'adresses : suppression impossible", "erreur", err)
		}
	}
}

// Boucle : lecture du disque au démarrage, puis une fois par jour.
func (l *Liste) Boucle(ctx context.Context, active func() bool) {
	tic := time.NewTicker(time.Minute)
	defer tic.Stop()
	for {
		l.Tour(ctx, heuresure.Maintenant(), active())
		select {
		case <-ctx.Done():
			return
		case <-tic.C:
		}
	}
}

// Tour : ce qui est dû à l'instant t.
func (l *Liste) Tour(ctx context.Context, t time.Time, active bool) {
	if !active {
		if l.Actives() {
			l.Supprimer()
		}
		return
	}
	l.mu.Lock()
	force, charge, coupes := l.force, l.etats != nil, l.coupes
	l.force = false
	du := force || l.essaiLe.IsZero() || t.Sub(l.essaiLe) >= relireEchec
	if du {
		l.essaiLe = t
	}
	l.mu.Unlock()
	if !charge {
		l.charger()
	}
	if !du {
		return
	}
	change := false
	for _, s := range l.sources() {
		l.mu.RLock()
		e := l.etats[s.Cle]
		l.mu.RUnlock()
		if !force && e.Erreur == "" && t.Sub(e.LueLe) < relire {
			continue
		}
		err := l.telecharger(ctx, s, coupes)
		if ctx.Err() != nil || errors.Is(err, errCoupee) {
			return
		}
		if err != nil {
			l.Journal.Warn("listes d'adresses : téléchargement", "liste", s.Nom, "erreur", err)
		}
		if !l.noterErreur(s, err, coupes) {
			return // réglage décoché pendant le téléchargement
		}
		change = change || err == nil
	}
	if change {
		l.charger()
	}
}

// noterErreur : résultat du dernier essai (nil : réussi). Faux si les listes
// ont été coupées depuis : il n'y a plus d'état où le noter.
func (l *Liste) noterErreur(s Source, err error, coupes int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.coupes != coupes || l.etats == nil {
		return false
	}
	e := l.etats[s.Cle]
	e.Erreur = ""
	if err != nil {
		e.Erreur = err.Error()
	}
	l.etats[s.Cle] = e
	return true
}

// telecharger : la liste, vérifiée, remplace le fichier d'avant.
func (l *Liste) telecharger(ctx context.Context, s Source, coupes int) error {
	var ps []netip.Prefix
	for _, u := range []string{s.URL, s.URL6} {
		if u == "" {
			continue
		}
		b, err := l.lire(ctx, u)
		if err != nil {
			return err
		}
		ps = append(ps, analyser(b, s.JSON)...)
	}
	if len(ps) < s.Mini {
		return fmt.Errorf("liste trop courte (%d adresses) : l'ancienne est gardée", len(ps))
	}
	var b bytes.Buffer
	for _, p := range ps {
		b.WriteString(p.String())
		b.WriteByte('\n')
	}
	tmp := l.chemin(s) + ".tmp"
	if err := os.WriteFile(tmp, b.Bytes(), 0o600); err != nil {
		return err
	}
	// Sous verrou : Supprimer passe avant (rien n'est posé) ou après (il
	// efface ce fichier).
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.coupes != coupes {
		_ = os.Remove(tmp)
		return errCoupee
	}
	return os.Rename(tmp, l.chemin(s))
}

func (l *Liste) lire(ctx context.Context, u string) ([]byte, error) {
	ctx, annuler := context.WithTimeout(ctx, delaiListe)
	defer annuler()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "mirador-stack")
	resp, err := l.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s : réponse %d", req.URL.Host, resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, tailleMax+1))
	if err == nil && len(b) > tailleMax {
		err = errors.New("liste trop grosse")
	}
	return b, err
}

// analyser : adresses et plages publiques d'une liste ; le reste est laissé.
func analyser(b []byte, enJSON bool) []netip.Prefix {
	var out []netip.Prefix
	// Pas de bufio.Scanner : une ligne de plus de 64 Kio l'arrêtait sans rien
	// dire, et le reste de la liste était perdu (SPEC § 554).
	for ligne := range bytes.Lines(b) {
		if len(out) >= lignesMax {
			break
		}
		if len(ligne) > 1024 { // ni une adresse, ni un objet JSON d'une plage
			continue
		}
		s := string(bytes.TrimSpace(ligne))
		if enJSON {
			var x struct {
				CIDR string `json:"cidr"`
			}
			if json.Unmarshal([]byte(s), &x) != nil {
				continue
			}
			s = x.CIDR
		}
		if s == "" || s[0] == '#' || s[0] == ';' {
			continue
		}
		p, err := netip.ParsePrefix(s)
		if err != nil {
			a, err := netip.ParseAddr(s)
			if err != nil || a.Zone() != "" {
				continue
			}
			a = a.Unmap()
			p = netip.PrefixFrom(a, a.BitLen())
		}
		if p = p.Masked(); acceptable(p) {
			out = append(out, p)
		}
	}
	return out
}

// acceptable : ni adresse privée, ni plage démesurée (une erreur dans une
// liste ne doit pas accuser la moitié d'Internet).
func acceptable(p netip.Prefix) bool {
	a := p.Addr()
	mini := 8
	if a.Is6() {
		mini = 19
	}
	return p.Bits() >= mini && a.IsGlobalUnicast() && !a.IsPrivate() && !a.Is4In6()
}

// charger : fichiers du disque → mémoire.
func (l *Liste) charger() {
	t := &table{plages: map[netip.Prefix]uint8{}}
	etats, vide := map[string]EtatSource{}, true
	l.mu.RLock()
	coupes := l.coupes
	for k, e := range l.etats {
		etats[k] = EtatSource{Erreur: e.Erreur}
	}
	l.mu.RUnlock()
	for i, s := range l.sources() {
		b, err := os.ReadFile(l.chemin(s))
		if err != nil {
			continue // jamais téléchargée
		}
		ps := analyser(b, false)
		e := etats[s.Cle]
		e.N = len(ps)
		if st, err := os.Stat(l.chemin(s)); err == nil {
			e.LueLe = st.ModTime()
		}
		etats[s.Cle] = e
		vide = false
		m := uint8(1) << i
		for _, p := range ps {
			switch a := p.Addr(); {
			case !p.IsSingleIP():
				t.plages[p] |= m
			case a.Is4():
				o := a.As4()
				t.v4 = append(t.v4, seule4{binary.BigEndian.Uint32(o[:]), m})
			default:
				t.v6 = append(t.v6, seule6{a, m})
			}
		}
	}
	slices.SortFunc(t.v4, func(a, b seule4) int { return cmp.Compare(a.ip, b.ip) })
	slices.SortFunc(t.v6, func(a, b seule6) int { return a.ip.Compare(b.ip) })
	t.v4 = fusionner(t.v4, func(a, b *seule4) bool {
		if a.ip == b.ip {
			a.masque |= b.masque
			return true
		}
		return false
	})
	t.v6 = fusionner(t.v6, func(a, b *seule6) bool {
		if a.ip == b.ip {
			a.masque |= b.masque
			return true
		}
		return false
	})
	for p := range t.plages {
		n := p.Bits()
		if p.Addr().Is6() {
			n += 1000
		}
		if !slices.Contains(t.tailles, n) {
			t.tailles = append(t.tailles, n)
		}
	}
	if vide {
		t = nil
	}
	l.mu.Lock()
	if l.coupes == coupes { // sinon : coupées pendant la lecture
		l.table, l.etats = t, etats
	}
	l.mu.Unlock()
}

// fusionner : une seule entrée par adresse (l trié).
func fusionner[T any](l []T, pareil func(a, b *T) bool) []T {
	n := 0
	for i := range l {
		if n > 0 && pareil(&l[n-1], &l[i]) {
			continue
		}
		l[n] = l[i]
		n++
	}
	return slices.Clip(l[:n])
}
