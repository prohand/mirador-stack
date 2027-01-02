// SPDX-License-Identifier: GPL-3.0-or-later

package journaux

import (
	"bytes"
	"context"
	"errors"
	"hash/crc32"
	"io"
	"math"
	"net/netip"
	"os"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"mirador-stack/internal/gardien"
	"mirador-stack/internal/server/stockage"
)

// Requete : recherche de logs. Les filtres se cumulent (ET).
type Requete struct {
	Debut, Fin int64             // millisecondes Unix, bornes comprises
	Champs     map[string]string // égalités exactes (host, job, unit, level…)
	// Variantes : autres valeurs acceptées pour un champ de Champs (ex.
	// anciens noms d'une machine renommée : son historique).
	Variantes map[string][]string
	// Exclus : valeurs refusées par champ (« − exclure » de la page Logs).
	Exclus map[string][]string
	// SansMots, SansTextes : une ligne qui contient l'un de ces mots entiers ou
	// de ces textes est laissée de côté, casse ignorée (SPEC § 341). Dans un
	// texte, « * » remplace n'importe quoi.
	SansMots   []string
	SansTextes []string
	Mots       string // mots entiers, tous présents, casse ignorée (rapide : filtre de Bloom)
	Contient   string // morceau de texte, casse ignorée (peut lire tous les blocs de la période) ; adresse IPv4 : entière, rapide
	Limite     int    // lignes renvoyées (défaut 500)
	// Depuis : machine → lignes écrites jusqu'à cette date (ms) laissées de
	// côté, pour cette recherche seulement (nom réutilisé, SPEC § 316).
	Depuis map[string]int64
}

// Resultat : lignes les plus récentes d'abord.
type Resultat struct {
	Lignes      []stockage.Ligne
	BlocsLus    int   // blocs décompressés
	BlocsSautes int   // blocs écartés par l'index ou le filtre de Bloom
	Tronque     bool  // limite de lignes, d'octets, de blocs ou de durée atteinte : il peut y en avoir d'autres
	TropLourd   bool  // coupé par LimitesRecherche.MaxOctets (Tronque est vrai aussi)
	Arrete      bool  // arrêtée par la durée ou le nombre de blocs (Tronque est vrai aussi) : des lignes peuvent manquer partout
	plancher    int64 // heure de la plus ancienne ligne gardée à la dernière coupure en octets
}

// LimitesRecherche : protection du serveur (brief : « limites de durée et de
// taille des recherches »).
type LimitesRecherche struct {
	MaxPeriode   time.Duration // écart Fin - Debut
	MaxLignes    int           // plafond de Requete.Limite
	MaxOctets    int           // mémoire des lignes gardées (0 : pas de limite ; une ligne au moins est rendue)
	MaxBlocs     int           // blocs décompressés par recherche
	Duree        time.Duration // temps de calcul
	Travailleurs int           // décompressions en parallèle
}

// LimitesRechercheDefaut : VPS de 2 cœurs ; une journée du parc ≈ 1 000 blocs.
func LimitesRechercheDefaut() LimitesRecherche {
	return LimitesRecherche{MaxPeriode: 31 * 24 * time.Hour, MaxLignes: 10_000, MaxOctets: 32 << 20, MaxBlocs: 20_000,
		Duree: 10 * time.Second, Travailleurs: 2}
}

// ErrRequete : requête refusée (période trop longue, bornes inversées).
var ErrRequete = errors.New("recherche refusée")

type candidat struct {
	chemin string
	b      bloc
}

// Chercher applique la requête. Les blocs sont lus du plus récent au plus
// ancien ; la recherche s'arrête dès que la limite de lignes est atteinte et
// qu'aucun bloc restant ne peut contenir de ligne plus récente.
func (m *Moteur) Chercher(ctx context.Context, r Requete, lim LimitesRecherche) (Resultat, error) {
	var res Resultat
	if r.Fin < r.Debut || time.Duration(r.Fin-r.Debut)*time.Millisecond > lim.MaxPeriode {
		return res, ErrRequete
	}
	if r.Limite <= 0 {
		r.Limite = 500
	}
	r.Limite = min(r.Limite, lim.MaxLignes)
	ctx, annuler := context.WithTimeout(ctx, lim.Duree)
	defer annuler()

	filtre := nouveauFiltre(r)
	candidats, enCours, fds, fermer, err := m.ouvrirBlocs(r, filtre)
	defer fermer()
	if err != nil {
		return res, err
	}
	// Le bloc pas encore écrit est cherché aussi (logs des 30 dernières secondes).
	for i := range enCours {
		if filtre.garde(&enCours[i]) {
			res.Lignes = append(res.Lignes, enCours[i])
		}
	}

	pas := max(1, lim.Travailleurs) * 2
	for debut := 0; debut < len(candidats); debut += pas {
		if ctx.Err() != nil || res.BlocsLus >= lim.MaxBlocs {
			res.Tronque, res.Arrete = true, true
			break
		}
		// Limite atteinte : les blocs restants (plus anciens) ne peuvent plus
		// donner de ligne plus récente que la dernière gardée.
		if len(res.Lignes) >= r.Limite || garderOctets(&res, lim.MaxOctets) {
			if len(res.Lignes) > r.Limite {
				res.Tronque = true // des lignes trouvées sont laissées de côté
			}
			garderPlusRecentes(&res.Lignes, r.Limite)
			if candidats[debut].b.tmax < res.Lignes[len(res.Lignes)-1].T {
				res.Tronque = true
				break
			}
		}
		vague := candidats[debut:min(debut+pas, len(candidats))]
		resultats := make([][]stockage.Ligne, len(vague))
		lus := make([]bool, len(vague))
		erreurs := make([]error, len(vague))
		var wg sync.WaitGroup
		sem := make(chan struct{}, max(1, lim.Travailleurs))
		for i, c := range vague {
			f := fds[c.chemin]
			if f == nil {
				continue
			}
			wg.Add(1)
			sem <- struct{}{}
			go func() {
				defer func() { <-sem; wg.Done() }()
				defer gardien.RattraperErreur("recherche dans les logs", &erreurs[i])
				resultats[i], lus[i], erreurs[i] = m.lireBloc(f, c.b, filtre)
			}()
		}
		wg.Wait()
		for i := range vague {
			switch {
			case errors.Is(erreurs[i], errBloc):
				m.BlocsAbimes.Add(1)
				m.opt.Journal.Warn("bloc de logs abîmé, ignoré", "fichier", vague[i].chemin, "position", vague[i].b.pos)
			case erreurs[i] != nil:
				return res, erreurs[i]
			}
			if lus[i] {
				res.BlocsLus++
			} else {
				res.BlocsSautes++
			}
			res.Lignes = append(res.Lignes, resultats[i]...)
		}
	}
	if len(res.Lignes) > r.Limite {
		res.Tronque = true
	}
	garderPlusRecentes(&res.Lignes, r.Limite)
	garderOctets(&res, lim.MaxOctets)
	return res, nil
}

// placeLigne : mémoire d'une ligne en plus de son texte (table des champs,
// en-têtes des chaînes), estimée largement.
const placeLigne = 400

func octetsLigne(l *stockage.Ligne) int {
	n := placeLigne + len(l.Msg)
	for k, v := range l.Champs {
		n += len(k) + len(v)
	}
	return n
}

// garderOctets (SPEC § 305) : les lignes les plus récentes qui tiennent dans
// max octets (une au moins). Un message peut faire 64 Kio : la limite en
// lignes ne suffit pas à borner la mémoire. Rend vrai si des lignes ont été
// retirées, à ce passage ou à un précédent.
func garderOctets(res *Resultat, max int) bool {
	if max <= 0 {
		return false
	}
	if res.TropLourd {
		// Lignes plus anciennes que celles déjà retirées : pas gardées,
		// sinon le résultat aurait un trou.
		res.Lignes = slices.DeleteFunc(res.Lignes, func(l stockage.Ligne) bool { return l.T < res.plancher })
	}
	total := 0
	for i := range res.Lignes {
		total += octetsLigne(&res.Lignes[i])
	}
	if total <= max {
		return res.TropLourd
	}
	garderPlusRecentes(&res.Lignes, len(res.Lignes)) // rangées
	n := 0
	for total = 0; n < len(res.Lignes); n++ {
		total += octetsLigne(&res.Lignes[n])
		if total > max && n > 0 {
			break
		}
	}
	if n < len(res.Lignes) {
		garderPlusRecentes(&res.Lignes, n)
		res.Tronque, res.TropLourd, res.plancher = true, true, res.Lignes[n-1].T
	}
	return res.TropLourd
}

// ouvrirBlocs : blocs de la période, lignes pas encore écrites et fichiers
// ouverts ; règle aussi les lignes cachées du filtre. fermer est à appeler à la
// fin, même en cas d'erreur.
func (m *Moteur) ouvrirBlocs(r Requete, filtre *filtre) (cs []candidat, enCours []stockage.Ligne, fds map[string]*os.File, fermer func(), err error) {
	fds = map[string]*os.File{}
	fermer = func() {
		for _, f := range fds {
			_ = f.Close()
		}
	}
	// Index lu et fichiers ouverts sans remplacement possible entre les
	// deux (effacement, revue du 17/12 : faux « blocs abîmés »).
	m.muRemplace.RLock()
	defer m.muRemplace.RUnlock()
	cs, enCours = m.candidats(r)
	filtre.masques = m.copieMasques()
	for h, le := range r.Depuis {
		if filtre.masques == nil {
			filtre.masques = make(map[string]int64, len(r.Depuis))
		}
		filtre.masques[h] = max(filtre.masques[h], le)
	}
	for _, c := range cs {
		if _, ok := fds[c.chemin]; !ok {
			f, err := os.Open(c.chemin) // #nosec G304 -- chemin de l'index
			if err != nil {
				if errors.Is(err, os.ErrNotExist) {
					continue // purgé entre-temps
				}
				return cs, enCours, fds, fermer, err
			}
			fds[c.chemin] = f
		}
	}
	return cs, enCours, fds, fermer, nil
}

// candidats : blocs (et lignes en attente) qui recoupent la période, du plus
// récent au plus ancien. Copie faite sous verrou : l'écriture continue pendant
// la recherche.
func (m *Moteur) candidats(r Requete) ([]candidat, []stockage.Ligne) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []candidat
	for _, f := range m.fichiers {
		if f.tmax < r.Debut || f.tmin > r.Fin {
			continue
		}
		for _, b := range f.blocs {
			if b.tmax >= r.Debut && b.tmin <= r.Fin {
				out = append(out, candidat{chemin: f.chemin, b: b})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].b.tmax > out[j].b.tmax })
	return out, m.lignesEnCours()
}

// lireBloc lit l'en-tête, écarte le bloc si l'index ou le Bloom le permettent,
// sinon décompresse et filtre. lu = le bloc a été décompressé.
func (m *Moteur) lireBloc(f *os.File, b bloc, filtre *filtre) (lignes []stockage.Ligne, lu bool, err error) {
	e, err := lireEntete(io.NewSectionReader(f, b.pos, maxEntete+16))
	if err != nil {
		return nil, false, errBloc
	}
	if !filtre.blocPossible(e) {
		return nil, false, nil
	}
	donnees := make([]byte, e.compresse)
	if _, err := f.ReadAt(donnees, b.pos+int64(e.tailleEntete)); err != nil {
		return nil, false, errBloc
	}
	if crc32.Checksum(donnees, crc) != e.crcDonnees {
		return nil, false, errBloc
	}
	brut, err := m.dec.DecodeAll(donnees, make([]byte, 0, e.brut))
	if err != nil || len(brut) != e.brut {
		return nil, true, errBloc
	}
	if !filtre.brutPossible(brut) {
		return nil, true, nil
	}
	err = decoderLignes(brut, e, func(l *stockage.Ligne) bool {
		if filtre.garde(l) {
			lignes = append(lignes, *l)
		}
		return true
	})
	if err != nil {
		return nil, true, errBloc
	}
	return lignes, true, nil
}

func garderPlusRecentes(l *[]stockage.Ligne, n int) {
	sort.SliceStable(*l, func(i, j int) bool { return (*l)[i].T > (*l)[j].T })
	if len(*l) > n {
		clear((*l)[n:])
		*l = (*l)[:n]
	}
}

// --- Filtre ------------------------------------------------------------------------

type filtre struct {
	r        Requete
	mots     []string
	seuls    []string // mots trop courts ou trop longs pour l'index, quand il n'y a qu'eux
	contient string
	adresse  bool     // contient est une adresse IPv4 entière (SPEC § 544)
	entiers  []string // mots de contient entourés d'autre chose : sûrement entiers dans la ligne
	sansMots []string
	sans     [][]string       // morceaux des textes exclus, dans l'ordre
	masques  map[string]int64 // machine → lignes cachées jusqu'à (ms), SPEC § 228
}

func nouveauFiltre(r Requete) *filtre {
	f := &filtre{r: r, contient: strings.ToLower(r.Contient)}
	mots(r.Mots, func(w string) { f.mots = append(f.mots, w) })
	if len(f.mots) == 0 {
		// Chercher « 5 » rendait toutes les lignes : mot laissé de côté, donc
		// plus aucun filtre (revue du 02/01). Il est cherché ligne par ligne.
		f.seuls = strings.FieldsFunc(strings.ToLower(r.Mots), horsMot)
	}
	if a, err := netip.ParseAddr(f.contient); err == nil && a.Is4() {
		f.adresse = true
	}
	// Les deux bouts du texte peuvent être des morceaux de mots.
	if i, j := strings.IndexFunc(f.contient, horsMot), strings.LastIndexFunc(f.contient, horsMot); i >= 0 {
		mots(f.contient[i:j+1], func(w string) { f.entiers = append(f.entiers, w) })
	}
	for _, w := range r.SansMots {
		if w != "" {
			f.sansMots = append(f.sansMots, strings.ToLower(w))
		}
	}
	for _, s := range r.SansTextes {
		if ms := morceaux(s); len(ms) > 0 {
			f.sans = append(f.sans, ms)
		}
	}
	return f
}

// blocPossible : faux si l'en-tête prouve qu'aucune ligne ne correspond.
func (f *filtre) blocPossible(e *entete) bool {
	if e.tmax < f.r.Debut || e.tmin > f.r.Fin {
		return false
	}
	for nom, v := range f.r.Champs {
		vals, connu := e.index[nom]
		if connu && vals != nil && !slices.Contains(vals, v) &&
			!slices.ContainsFunc(f.r.Variantes[nom], func(x string) bool { return slices.Contains(vals, x) }) {
			return false // champ indexé, aucune valeur acceptée dans le bloc
		}
	}
	// Toutes les machines du bloc sont exclues : rien à y trouver. Seulement
	// pour « host », que chaque ligne porte : l'index ne dit pas qu'une ligne
	// n'a pas un champ (exclure un conteneur cachait aussi les lignes du
	// journal système du même bloc, revue du 22/12, SPEC § 285).
	if exclus := f.r.Exclus["host"]; len(exclus) > 0 {
		if vals := e.index["host"]; len(vals) > 0 && !slices.ContainsFunc(vals, func(x string) bool { return !slices.Contains(exclus, x) }) {
			return false
		}
	}
	for _, l := range [][]string{f.mots, f.entiers} {
		for _, w := range l {
			if !peutContenir(e.bloomK, e.bloom, w) {
				return false
			}
		}
	}
	return !f.adresse || e.bloomK < bloomAdresses || peutContenir(e.bloomK, e.bloom, f.contient)
}

// brutPossible : faux si le texte cherché n'est nulle part dans le bloc
// décompressé. Évite de découper toutes ses lignes pour rien.
func (f *filtre) brutPossible(brut []byte) bool {
	if f.contient == "" || strings.ContainsFunc(f.contient, func(r rune) bool { return r >= utf8.RuneSelf }) {
		return true
	}
	if strings.ContainsFunc(f.contient, unicode.IsLetter) {
		brut = bytes.ToLower(brut)
	}
	return bytes.Contains(brut, []byte(f.contient))
}

func (f *filtre) garde(l *stockage.Ligne) bool {
	var bas string
	return f.gardeBas(l, &bas)
}

// FiltreLigne : le filtre d'une recherche, pour des lignes qui arrivent
// (alertes sur les logs, SPEC § 354). La période n'est pas regardée.
type FiltreLigne struct{ f *filtre }

// NouveauFiltreLigne prépare le filtre d'une recherche.
func NouveauFiltreLigne(r Requete) *FiltreLigne {
	r.Debut, r.Fin = math.MinInt64, math.MaxInt64
	return &FiltreLigne{nouveauFiltre(r)}
}

// Garde : la ligne répond-elle à la recherche ? bas : message en minuscules,
// rempli au premier besoin puis partagé entre les filtres d'une même ligne.
func (f *FiltreLigne) Garde(l *stockage.Ligne, bas *string) bool { return f.f.gardeBas(l, bas) }

func (f *filtre) gardeBas(l *stockage.Ligne, minuscules *string) bool {
	if l.T < f.r.Debut || l.T > f.r.Fin {
		return false
	}
	if jusqu, ok := f.masques[l.Champs["host"]]; ok && l.T <= jusqu {
		return false // machine supprimée, logs cachés
	}
	for nom, v := range f.r.Champs {
		if x := l.Champs[nom]; x != v && !slices.Contains(f.r.Variantes[nom], x) {
			return false
		}
	}
	for nom, exclus := range f.r.Exclus {
		if slices.Contains(exclus, l.Champs[nom]) {
			return false
		}
	}
	if len(f.mots) == 0 && len(f.seuls) == 0 && f.contient == "" && len(f.sansMots) == 0 && len(f.sans) == 0 {
		return true
	}
	if *minuscules == "" {
		*minuscules = strings.ToLower(l.Msg)
	}
	bas := *minuscules
	for _, l := range [][]string{f.mots, f.seuls} {
		for _, w := range l {
			if !contientMot(bas, w) {
				return false
			}
		}
	}
	if f.adresse {
		if !contientAdresse(bas, f.contient) {
			return false
		}
	} else if f.contient != "" && !strings.Contains(bas, f.contient) {
		return false
	}
	return !slices.ContainsFunc(f.sansMots, func(w string) bool { return contientMot(bas, w) }) &&
		!slices.ContainsFunc(f.sans, func(ms []string) bool { return contientMorceaux(bas, ms) })
}

// morceaux : texte découpé aux « * », en minuscules (vide : rien à chercher).
func morceaux(s string) []string {
	return slices.DeleteFunc(strings.Split(strings.ToLower(s), "*"), func(x string) bool { return strings.TrimSpace(x) == "" })
}

// contientMorceaux : les morceaux sont dans s, dans l'ordre. Un seul passage :
// prendre chaque morceau au plus tôt suffit.
func contientMorceaux(s string, ms []string) bool {
	for _, m := range ms {
		i := strings.Index(s, m)
		if i < 0 {
			return false
		}
		s = s[i+len(m):]
	}
	return true
}

// contientMot : w apparaît dans s comme mot entier (pas au milieu d'un autre).
func contientMot(s, w string) bool {
	for i := 0; ; {
		j := strings.Index(s[i:], w)
		if j < 0 {
			return false
		}
		debut, fin := i+j, i+j+len(w)
		avant, _ := utf8.DecodeLastRuneInString(s[:debut])
		apres, _ := utf8.DecodeRuneInString(s[fin:])
		if (debut == 0 || !estLettre(avant)) && (fin == len(s) || !estLettre(apres)) {
			return true
		}
		i = debut + 1
	}
}

func horsMot(r rune) bool { return !estLettre(r) }

func estLettre(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
