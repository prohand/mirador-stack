// SPDX-License-Identifier: GPL-3.0-or-later

// Package cve dit quelles failles (CVE) corrige chaque mise à jour de
// sécurité en attente, et leur gravité (demande du 20/12, SPEC § 248.7).
//
// Source : OSV.dev (base publique de Google, données de Debian et
// d'Ubuntu). Pour un paquet source et une distribution, OSV donne les
// failles qui touchent une version ; les failles corrigées par la mise à
// jour sont celles de la version installée moins celles de la nouvelle.
// La gravité vient du détail de chaque faille : priorité d'Ubuntu, sinon
// note CVSS 3, sinon urgence de Debian.
//
// Vie privée : DÉSACTIVÉ PAR DÉFAUT (Réglages › Interface). Activé, le
// serveur envoie à api.osv.dev le nom des paquets sources, leurs versions
// et la distribution ; jamais le nom ni l'adresse d'une machine. Une même
// mise à jour présente sur 50 machines n'est demandée qu'une fois.
//
// Coût : un tour par heure ; chaque mise à jour est relue une fois par
// jour (6 h après une erreur), le détail d'une faille une fois par mois.
// Réponses bornées, https seulement, adresse figée dans le code.
package cve

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"math"
	"net"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"mirador-stack/internal/adresses"
	"mirador-stack/internal/gardien"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/heuresure"
	"mirador-stack/internal/server/paquets"
)

const (
	// URLOSV : API d'OSV.dev (figée ; remplacée seulement par les tests).
	URLOSV = "https://api.osv.dev"
	// relireApres : une mise à jour est relue une fois par jour (de
	// nouvelles failles peuvent être rattachées à une version connue).
	relireApres  = 24 * time.Hour
	relireErreur = 6 * time.Hour
	// Gravité relue au bout de 7 jours si elle est inconnue (« pas encore
	// évaluée »), 30 jours sinon.
	relireGraviteInconnue = 7 * 24 * time.Hour
	relireGravite         = 30 * 24 * time.Hour
	// oubli : mise à jour plus attendue par aucune machine depuis 7 jours.
	oubli = 7 * 24 * time.Hour
	// Bornes d'un tour : 300 mises à jour demandées, 300 détails lus (4 à la
	// fois, ~30 s ; un premier noyau à 1 500 failles prend 5 tours).
	maxClesTour    = 300
	maxDetailsTour = 300
	clesParRequete = 100 // 200 questions par requête (OSV : 1000 au plus)
	// pagesMax : suite d'une réponse longue, 1 000 failles par page (noyau
	// Linux de Debian 12 : 11 pages, ~4 s chacune, mesuré le 20/12).
	pagesMax        = 15
	tailleMaxLot    = 8 << 20
	tailleMaxDetail = 1 << 20
)

// Gravités, de la plus faible à la plus forte (vide : inconnue).
const (
	Faible   = "faible"
	Moyenne  = "moyenne"
	Haute    = "haute"
	Critique = "critique"
)

// rangGravite : pour trier et garder la pire.
func rangGravite(g string) int {
	switch g {
	case Critique:
		return 4
	case Haute:
		return 3
	case Moyenne:
		return 2
	case Faible:
		return 1
	}
	return 0
}

// PlusGrave : la pire de deux gravités.
func PlusGrave(a, b string) string {
	if rangGravite(b) > rangGravite(a) {
		return b
	}
	return a
}

// Cle : une mise à jour (paquet source, de la version avant à après).
type Cle struct {
	Ecosysteme, Paquet, Avant, Apres string
}

// Faille : une faille corrigée.
type Faille struct {
	ID      string // identifiant OSV (DEBIAN-CVE-2024-0727)
	CVE     string // CVE-2024-0727
	Gravite string // faible… critique, vide si inconnue
	Score   float64
	// Exploitee : déjà utilisée par des attaquants (liste de la CISA, SPEC
	// § 344) ; Rancon : par un rançongiciel.
	Exploitee, Rancon bool
}

// Correction : ce que corrige une mise à jour.
type Correction struct {
	Failles   []Faille // la plus grave d'abord
	Pire      string   // gravité la plus forte (vide : inconnue ou aucune faille)
	Exploites int      // failles déjà utilisées par des attaquants
	VerifieLe time.Time
	Erreur    string
}

// Ecosysteme : nom de la distribution pour OSV d'après /etc/os-release
// (étiquettes id et version_id de node_os_info). Debian et Ubuntu
// seulement ; vide sinon (Debian testing, dérivées, rpm).
func Ecosysteme(id, version string) string {
	if !reVersionOS.MatchString(version) {
		return ""
	}
	switch id {
	case "debian":
		v, _, _ := strings.Cut(version, ".")
		return "Debian:" + v
	case "ubuntu":
		// Versions LTS : année paire, mois d'avril (22.04, 24.04).
		var a, m int
		if _, err := fmt.Sscanf(version, "%d.%d", &a, &m); err == nil && a%2 == 0 && m == 4 {
			return "Ubuntu:" + version + ":LTS"
		}
		return "Ubuntu:" + version
	}
	return ""
}

var reVersionOS = regexp.MustCompile(`^[0-9]{1,2}(\.[0-9]{1,2})?$`)

// reCVE : identifiants OSV gardés : les fiches par CVE de Debian et
// d'Ubuntu (les avis DSA, DLA et USN regroupent les mêmes CVE).
var reCVE = regexp.MustCompile(`^(DEBIAN|UBUNTU)-(CVE-[0-9]{4}-[0-9]{4,7})$`)

// cveDe : « DEBIAN-CVE-2024-0727 » → « CVE-2024-0727 » (vide si ce n'est
// pas une fiche par CVE).
func cveDe(id string) string {
	if m := reCVE.FindStringSubmatch(id); m != nil {
		return m[2]
	}
	return ""
}

// Lecteur : requêtes instantanées sur les métriques.
type Lecteur interface {
	Instant(ctx context.Context, expr string, t time.Time) ([]alertes.Echantillon, error)
}

// Suivi : le tour de fond.
type Suivi struct {
	DB      *sql.DB
	Lecteur Lecteur
	Client  *http.Client
	Journal *slog.Logger
	// Active : réglage « Failles des mises à jour (OSV.dev) ». Faux : aucune
	// requête dehors.
	Active func() bool
	URL    string // URLOSV par défaut
	// URLListe : URLExploitees par défaut (SPEC § 344).
	URLListe string

	mu      sync.Mutex
	demande bool // « Vérifier maintenant »

	clientUn     sync.Once
	clientDefaut *http.Client
}

// Demander : tour dans la minute (case cochée, bouton).
func (s *Suivi) Demander() {
	s.mu.Lock()
	s.demande = true
	s.mu.Unlock()
}

// Boucle : premier tour 3 min après le démarrage, puis toutes les heures
// (dans la minute après une demande).
func (s *Suivi) Boucle(ctx context.Context) {
	if s.Journal == nil {
		s.Journal = slog.New(slog.DiscardHandler)
	}
	prochain := time.Now().Add(3 * time.Minute)
	tic := time.NewTicker(time.Minute)
	defer tic.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tic.C:
		}
		s.mu.Lock()
		d := s.demande
		s.demande = false
		s.mu.Unlock()
		if !d && time.Now().Before(prochain) {
			continue
		}
		prochain = time.Now().Add(time.Hour)
		if s.Active == nil || !s.Active() {
			continue
		}
		if err := s.Tour(ctx, heuresure.Maintenant()); err != nil {
			s.Journal.Warn("failles des mises à jour (OSV)", "erreur", err)
		}
	}
}

// Attendues : les mises à jour de sécurité attendues par le parc, d'après
// les métriques (paquet source si l'agent l'envoie, sinon nom du paquet).
// Chaque mise à jour garde les machines qui l'attendent.
func Attendues(ctx context.Context, l Lecteur, t time.Time) (map[Cle][]string, error) {
	osEch, err := l.Instant(ctx, `max by (instance, id, version_id) (last_over_time(node_os_info[2h]))`, t)
	if err != nil {
		return nil, err
	}
	eco := map[string]string{}
	for _, e := range osEch {
		if ec := Ecosysteme(e.Etiquettes.Get("id"), e.Etiquettes.Get("version_id")); ec != "" {
			eco[e.Etiquettes.Get("instance")] = ec
		}
	}
	out := map[Cle][]string{}
	if len(eco) == 0 {
		return out, nil
	}
	// Par lots de 10 machines : le lecteur refuse plus de 2 000 séries par
	// requête. En une seule, plus aucune faille n'était cherchée sur un grand
	// parc en retard de mises à jour (SPEC § 274).
	var ech []alertes.Echantillon
	for _, sel := range paquets.Lots(slices.Collect(maps.Keys(eco)), paquets.MachinesParLot) {
		x, err := l.Instant(ctx, `last_over_time(apt_upgrade_package`+strings.TrimSuffix(sel, "}")+`, security="1"}[15m])`, t)
		if err != nil {
			return nil, err
		}
		ech = append(ech, alertes.ParMachine(x, paquets.ParMachine)...)
	}
	for _, e := range ech {
		inst := e.Etiquettes.Get("instance")
		ec := eco[inst]
		if ec == "" {
			continue
		}
		if k := CleDe(ec, e.Etiquettes.Get("package"), e.Etiquettes.Get("source"), e.Etiquettes.Get("from"), e.Etiquettes.Get("to")); k.Paquet != "" {
			if !slices.Contains(out[k], inst) {
				out[k] = append(out[k], inst)
			}
		}
	}
	return out, nil
}

// CleDe : la mise à jour d'un paquet binaire (source vide : le nom du
// paquet, sans « :architecture »). Paquet vide : rien à demander.
func CleDe(ecosysteme, paquet, source, avant, apres string) Cle {
	if source == "" {
		source, _, _ = strings.Cut(paquet, ":")
	}
	if ecosysteme == "" || source == "" || avant == "" || apres == "" || len(source) > 128 || len(avant) > 64 || len(apres) > 64 {
		return Cle{}
	}
	return Cle{Ecosysteme: ecosysteme, Paquet: source, Avant: avant, Apres: apres}
}

// Tour : note les mises à jour attendues, demande à OSV celles qui ne sont
// pas connues ou trop anciennes, puis la gravité des failles nouvelles.
func (s *Suivi) Tour(ctx context.Context, t time.Time) error {
	attendues, err := Attendues(ctx, s.Lecteur, t)
	if err != nil {
		return err
	}
	// Notées comme vues (ménage après 7 jours sans machine).
	for k := range attendues {
		if _, err := s.DB.ExecContext(ctx, `INSERT INTO cve_paquets(ecosysteme, paquet, avant, apres, vu_le) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT(ecosysteme, paquet, avant, apres) DO UPDATE SET vu_le = excluded.vu_le`,
			k.Ecosysteme, k.Paquet, k.Avant, k.Apres, t.Unix()); err != nil {
			return err
		}
	}
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM cve_paquets WHERE vu_le < ?`, heuresure.PourPurger(t).Add(-oubli).Unix()); err != nil {
		return err
	}
	// À relire : jamais vues, ou trop anciennes.
	rows, err := s.DB.QueryContext(ctx, `SELECT ecosysteme, paquet, avant, apres FROM cve_paquets
		WHERE verifie_le < ?1 OR (erreur != '' AND verifie_le < ?2) OR verifie_le > ?3 ORDER BY verifie_le, paquet`,
		t.Add(-relireApres).Unix(), t.Add(-relireErreur).Unix(), t.Add(time.Hour).Unix()) // daté du futur : à refaire
	if err != nil {
		return err
	}
	var aLire []Cle
	for rows.Next() {
		var k Cle
		if err := rows.Scan(&k.Ecosysteme, &k.Paquet, &k.Avant, &k.Apres); err != nil {
			_ = rows.Close()
			return err
		}
		if len(attendues[k]) > 0 { // plus attendue nulle part : rien à demander
			aLire = append(aLire, k)
		}
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	aLire = partager(aLire, attendues, maxClesTour)
	var premiere error
	for i := 0; i < len(aLire); i += clesParRequete {
		lot := aLire[i:min(i+clesParRequete, len(aLire))]
		corrigees, erreurs, err := s.demanderLot(ctx, lot)
		for _, k := range lot {
			texte, msg := strings.Join(corrigees[k], " "), erreurs[k]
			if err != nil {
				msg = err.Error()
			}
			if msg != "" {
				texte = ""
			}
			if _, e := s.DB.ExecContext(ctx, `UPDATE cve_paquets SET corrigees = CASE WHEN ? = '' THEN ? ELSE corrigees END,
				verifie_le = ?, erreur = ? WHERE ecosysteme = ? AND paquet = ? AND avant = ? AND apres = ?`,
				msg, texte, t.Unix(), msg, k.Ecosysteme, k.Paquet, k.Avant, k.Apres); e != nil {
				return e
			}
		}
		if err != nil && premiere == nil {
			premiere = err
		}
	}
	if err := s.lireGravites(ctx, t); err != nil && premiere == nil {
		premiere = err
	}
	if err := s.lireExploitees(ctx, t); err != nil && premiere == nil {
		premiere = fmt.Errorf("failles exploitées (CISA) : %w", err)
	}
	if err := s.noterACorriger(ctx, attendues); err != nil && premiere == nil {
		premiere = err
	}
	return premiere
}

// partager : max mises à jour au plus, chaque machine à son tour (la plus
// ancienne de sa liste d'abord). Une machine qui en annonce beaucoup ne
// retarde pas les autres (SPEC § 318).
func partager(cles []Cle, attendues map[Cle][]string, max int) []Cle {
	if len(cles) <= max {
		return cles
	}
	files := map[string][]Cle{}
	for _, k := range cles {
		for _, m := range attendues[k] {
			files[m] = append(files[m], k)
		}
	}
	noms := slices.Sorted(maps.Keys(files))
	prises := map[Cle]bool{}
	out := make([]Cle, 0, max)
	for len(out) < max {
		avance := false
		for _, m := range noms {
			f := files[m]
			for len(f) > 0 && prises[f[0]] {
				f = f[1:]
			}
			if len(f) > 0 && len(out) < max {
				prises[f[0]] = true
				out = append(out, f[0])
				f, avance = f[1:], true
			}
			files[m] = f
		}
		if !avance {
			break
		}
	}
	return out
}

// --- OSV : questions par lot -------------------------------------------------

type questionOSV struct {
	Paquet struct {
		Nom        string `json:"name"`
		Ecosysteme string `json:"ecosystem"`
	} `json:"package"`
	Version   string `json:"version"`
	PageToken string `json:"page_token,omitempty"`
}

type reponseLot struct {
	Resultats []struct {
		Failles []struct {
			ID string `json:"id"`
		} `json:"vulns"`
		Suite string `json:"next_page_token"`
	} `json:"results"`
}

// demanderLot : pour chaque mise à jour, failles de la version installée
// moins celles de la nouvelle (fiches par CVE seulement). erreurs : mises
// à jour dont la réponse dépasse pagesMax pages (les autres sont gardées).
func (s *Suivi) demanderLot(ctx context.Context, lot []Cle) (map[Cle][]string, map[Cle]string, error) {
	// Deux questions par mise à jour : version avant, version après.
	qs := make([]questionOSV, 0, 2*len(lot))
	for _, k := range lot {
		for _, v := range []string{k.Avant, k.Apres} {
			var q questionOSV
			q.Paquet.Nom, q.Paquet.Ecosysteme, q.Version = k.Paquet, k.Ecosysteme, v
			qs = append(qs, q)
		}
	}
	ids := make([]map[string]bool, len(qs))
	for i := range ids {
		ids[i] = map[string]bool{}
	}
	// Questions encore ouvertes (réponse en plusieurs pages).
	ouvertes := make([]int, len(qs))
	for i := range ouvertes {
		ouvertes[i] = i
	}
	tropLongue := map[int]bool{}
	for page := 0; len(ouvertes) > 0; page++ {
		if page >= pagesMax {
			for _, i := range ouvertes {
				tropLongue[i] = true
			}
			break
		}
		envoi := struct {
			Questions []questionOSV `json:"queries"`
		}{}
		for _, i := range ouvertes {
			envoi.Questions = append(envoi.Questions, qs[i])
		}
		var r reponseLot
		if err := s.poster(ctx, "/v1/querybatch", envoi, &r, tailleMaxLot); err != nil {
			return nil, nil, err
		}
		if len(r.Resultats) != len(ouvertes) {
			return nil, nil, fmt.Errorf("réponse d'OSV : %d résultats pour %d questions", len(r.Resultats), len(ouvertes))
		}
		var suite []int
		for j, res := range r.Resultats {
			i := ouvertes[j]
			for _, f := range res.Failles {
				if cveDe(f.ID) != "" {
					ids[i][f.ID] = true
				}
			}
			if res.Suite != "" {
				qs[i].PageToken = res.Suite
				suite = append(suite, i)
			}
		}
		ouvertes = suite
	}
	out, erreurs := map[Cle][]string{}, map[Cle]string{}
	for n, k := range lot {
		if tropLongue[2*n] || tropLongue[2*n+1] {
			erreurs[k] = fmt.Sprintf("plus de %d failles connues pour ce paquet", pagesMax*1000)
			continue
		}
		avant, apres := ids[2*n], ids[2*n+1]
		var corr []string
		for id := range avant {
			if !apres[id] {
				corr = append(corr, id)
			}
		}
		sort.Strings(corr)
		out[k] = corr
	}
	return out, erreurs, nil
}

// --- OSV : détail d'une faille (gravité) ---------------------------------------

type detailOSV struct {
	Severites []struct {
		Type  string `json:"type"`
		Score string `json:"score"`
	} `json:"severity"`
	Touches []struct {
		Ecosysteme struct {
			Urgence  string `json:"urgency"`
			Priorite string `json:"priority"`
		} `json:"ecosystem_specific"`
	} `json:"affected"`
}

// lireGravites : détail des failles sans gravité connue (ou trop
// ancienne), maxDetailsTour au plus par tour, 4 à la fois.
func (s *Suivi) lireGravites(ctx context.Context, t time.Time) error {
	// Les mises à jour qui corrigent le moins de failles d'abord : le
	// noyau (des centaines) ne prive pas les autres paquets de gravité.
	rows, err := s.DB.QueryContext(ctx, `SELECT corrigees FROM cve_paquets WHERE corrigees != ''
		ORDER BY length(corrigees), paquet`)
	if err != nil {
		return err
	}
	var listes [][]string
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			_ = rows.Close()
			return err
		}
		listes = append(listes, strings.Fields(c))
	}
	_ = rows.Close()
	connus := map[string]bool{}
	rows, err = s.DB.QueryContext(ctx, `SELECT id FROM cve_gravites WHERE lu_le >= CASE WHEN gravite = '' THEN ? ELSE ? END`,
		t.Add(-relireGraviteInconnue).Unix(), t.Add(-relireGravite).Unix())
	if err != nil {
		return err
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return err
		}
		connus[id] = true
	}
	_ = rows.Close()
	var aLire []string
	for _, l := range listes {
		for _, id := range l {
			if len(aLire) < maxDetailsTour && !connus[id] {
				aLire = append(aLire, id)
				connus[id] = true // une fois
			}
		}
	}
	type lu struct {
		id, gravite string
		score       float64
		err         error
	}
	res := make(chan lu)
	file := make(chan string)
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for id := range file {
				l := lu{id: id}
				func() { // une réponse mal lue n'arrête ni les autres ni le serveur
					defer gardien.RattraperErreur("failles (CVE)", &l.err)
					var d detailOSV
					l.err = s.lire(ctx, "/v1/vulns/"+id, &d)
					l.gravite, l.score = graviteDe(d)
				}()
				res <- l
			}
		}()
	}
	go func() {
		defer gardien.Rattraper("failles (CVE)")
		defer close(res) // la lecture ci-dessous s'arrête quoi qu'il arrive
		for _, id := range aLire {
			file <- id
		}
		close(file)
		wg.Wait()
	}()
	var premiere error
	for r := range res {
		if r.err != nil {
			if premiere == nil {
				premiere = r.err
			}
			continue
		}
		if _, err := s.DB.ExecContext(ctx, `INSERT INTO cve_gravites(id, gravite, score, lu_le) VALUES (?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET gravite = excluded.gravite, score = excluded.score, lu_le = excluded.lu_le`,
			r.id, r.gravite, r.score, t.Unix()); err != nil && premiere == nil {
			premiere = err
		}
	}
	// Ménage : gravités plus lues depuis 6 mois.
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM cve_gravites WHERE lu_le < ?`, heuresure.PourPurger(t).Add(-180*24*time.Hour).Unix()); err != nil && premiere == nil {
		premiere = err
	}
	return premiere
}

// graviteDe : priorité d'Ubuntu, sinon note CVSS 3, sinon urgence de
// Debian (« not yet assigned » : inconnue).
func graviteDe(d detailOSV) (string, float64) {
	score := 0.0
	for _, s := range d.Severites {
		if s.Type == "CVSS_V3" {
			if sc, ok := ScoreCVSS3(s.Score); ok && sc > score {
				score = sc
			}
		}
	}
	for _, s := range d.Severites {
		if s.Type == "Ubuntu" {
			if g := depuisMot(s.Score); g != "" {
				return g, score
			}
		}
	}
	if score > 0 {
		return GraviteScore(score), score
	}
	pire := ""
	for _, a := range d.Touches {
		pire = PlusGrave(pire, depuisMot(a.Ecosysteme.Urgence))
		pire = PlusGrave(pire, depuisMot(a.Ecosysteme.Priorite))
	}
	return pire, 0
}

// depuisMot : mots de Debian et d'Ubuntu (« low », « medium** »…).
func depuisMot(m string) string {
	m = strings.ToLower(strings.TrimRight(strings.TrimSpace(m), "*"))
	switch m {
	case "negligible", "unimportant", "low":
		return Faible
	case "medium":
		return Moyenne
	case "high":
		return Haute
	case "critical":
		return Critique
	}
	return ""
}

// GraviteScore : échelle de CVSS 3 (0,1–3,9 faible, 4–6,9 moyenne,
// 7–8,9 haute, 9–10 critique).
func GraviteScore(s float64) string {
	switch {
	case s >= 9:
		return Critique
	case s >= 7:
		return Haute
	case s >= 4:
		return Moyenne
	case s > 0:
		return Faible
	}
	return ""
}

// ScoreCVSS3 : note de base d'un vecteur CVSS 3.0 ou 3.1
// (« CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H » → 9,8), d'après la
// spécification publique du FIRST.
func ScoreCVSS3(vecteur string) (float64, bool) {
	parts := strings.Split(vecteur, "/")
	if len(parts) < 9 || (parts[0] != "CVSS:3.1" && parts[0] != "CVSS:3.0") {
		return 0, false
	}
	m := map[string]string{}
	for _, p := range parts[1:] {
		k, v, ok := strings.Cut(p, ":")
		if !ok {
			return 0, false
		}
		m[k] = v
	}
	poids := func(cle string, table map[string]float64) (float64, bool) {
		v, ok := table[m[cle]]
		return v, ok
	}
	change := m["S"] == "C"
	if m["S"] != "C" && m["S"] != "U" {
		return 0, false
	}
	av, ok1 := poids("AV", map[string]float64{"N": 0.85, "A": 0.62, "L": 0.55, "P": 0.2})
	ac, ok2 := poids("AC", map[string]float64{"L": 0.77, "H": 0.44})
	tablePR := map[string]float64{"N": 0.85, "L": 0.62, "H": 0.27}
	if change {
		tablePR = map[string]float64{"N": 0.85, "L": 0.68, "H": 0.5}
	}
	pr, ok3 := poids("PR", tablePR)
	ui, ok4 := poids("UI", map[string]float64{"N": 0.85, "R": 0.62})
	cia := map[string]float64{"H": 0.56, "L": 0.22, "N": 0}
	c, ok5 := poids("C", cia)
	i, ok6 := poids("I", cia)
	a, ok7 := poids("A", cia)
	if !(ok1 && ok2 && ok3 && ok4 && ok5 && ok6 && ok7) {
		return 0, false
	}
	iss := 1 - (1-c)*(1-i)*(1-a)
	impact := 6.42 * iss
	if change {
		impact = 7.52*(iss-0.029) - 3.25*math.Pow(iss-0.02, 15)
	}
	if impact <= 0 {
		return 0, true
	}
	expl := 8.22 * av * ac * pr * ui
	if change {
		return arrondiSup(math.Min(1.08*(impact+expl), 10)), true
	}
	return arrondiSup(math.Min(impact+expl, 10)), true
}

// arrondiSup : arrondi au dixième supérieur (« Roundup » de CVSS 3.1).
func arrondiSup(x float64) float64 {
	n := int64(math.Round(x * 100000))
	if n%10000 == 0 {
		return float64(n) / 100000
	}
	return float64(n/10000+1) / 10
}

// --- HTTP -------------------------------------------------------------------------

// ClientHTTP : le même client (proxy, pas de redirection hors https) pour les
// autres listes publiques (SPEC § 356).
func ClientHTTP() *http.Client { return clientOSV() }

// clientOSV : https seulement, sans redirection, adresses internes
// refusées (comme RDAP, revue du 28/11).
func clientOSV() *http.Client {
	d := &net.Dialer{Timeout: 10 * time.Second, Control: adresses.Controle(adresses.InterditeServeur, "interne refusée (failles)")}
	return &http.Client{Timeout: 60 * time.Second,
		Transport: &http.Transport{Proxy: nil, DialContext: d.DialContext, TLSHandshakeTimeout: 10 * time.Second,
			MaxIdleConns: 4, IdleConnTimeout: time.Minute},
		CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("redirection refusée") }}
}

func (s *Suivi) adresse(chemin string) (string, error) {
	base := s.URL
	if base == "" {
		base = URLOSV
	}
	if !strings.HasPrefix(base, "https://") {
		return "", errors.New("adresse non https")
	}
	return base + chemin, nil
}

func (s *Suivi) client() *http.Client {
	if s.Client != nil {
		return s.Client
	}
	// Un seul client : ses connexions restent ouvertes d'une question à
	// l'autre (avant : une nouvelle connexion TLS par faille demandée).
	s.clientUn.Do(func() { s.clientDefaut = clientOSV() })
	return s.clientDefaut
}

func (s *Suivi) poster(ctx context.Context, chemin string, envoi, v any, max int64) error {
	adr, err := s.adresse(chemin)
	if err != nil {
		return err
	}
	corps, err := json.Marshal(envoi)
	if err != nil {
		return err
	}
	ctx, annuler := context.WithTimeout(ctx, 60*time.Second)
	defer annuler()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, adr, bytes.NewReader(corps))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	return s.faire(req, v, max)
}

func (s *Suivi) lire(ctx context.Context, chemin string, v any) error {
	adr, err := s.adresse(chemin)
	if err != nil {
		return err
	}
	ctx, annuler := context.WithTimeout(ctx, 20*time.Second)
	defer annuler()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, adr, nil)
	if err != nil {
		return err
	}
	return s.faire(req, v, tailleMaxDetail)
}

func (s *Suivi) faire(req *http.Request, v any, max int64) error {
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "mirador-stack")
	resp, err := s.client().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("%s : réponse %d", req.URL.Host, resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, max)).Decode(v)
}

// --- Lecture pour la console ----------------------------------------------------

// Lire : ce que corrige chaque mise à jour demandée (absente : pas encore
// vérifiée). Une requête par mise à jour au plus, et une pour les gravités.
func Lire(ctx context.Context, db *sql.DB, cles []Cle) (map[Cle]Correction, error) {
	out := map[Cle]Correction{}
	ids := map[string]bool{}
	for _, k := range cles {
		if _, ok := out[k]; ok || k.Paquet == "" {
			continue
		}
		var corr, erreur string
		var le int64
		err := db.QueryRowContext(ctx, `SELECT corrigees, verifie_le, erreur FROM cve_paquets
			WHERE ecosysteme = ? AND paquet = ? AND avant = ? AND apres = ?`, k.Ecosysteme, k.Paquet, k.Avant, k.Apres).Scan(&corr, &le, &erreur)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && le == 0) {
			continue
		}
		if err != nil {
			return nil, err
		}
		c := Correction{VerifieLe: time.Unix(le, 0), Erreur: erreur}
		for _, id := range strings.Fields(corr) {
			c.Failles = append(c.Failles, Faille{ID: id, CVE: cveDe(id)})
			ids[id] = true
		}
		out[k] = c
	}
	if len(ids) == 0 {
		return out, nil
	}
	gravites := map[string]Faille{}
	rows, err := db.QueryContext(ctx, `SELECT id, gravite, score FROM cve_gravites`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var f Faille
		if err := rows.Scan(&f.ID, &f.Gravite, &f.Score); err != nil {
			_ = rows.Close()
			return nil, err
		}
		if ids[f.ID] {
			gravites[f.ID] = f
		}
	}
	_ = rows.Close()
	exp, err := lesExploitees(ctx, db)
	if err != nil {
		return nil, err
	}
	for k, c := range out {
		for i := range c.Failles {
			if g, ok := gravites[c.Failles[i].ID]; ok {
				c.Failles[i].Gravite, c.Failles[i].Score = g.Gravite, g.Score
			}
			c.Pire = PlusGrave(c.Pire, c.Failles[i].Gravite)
			if x, ok := exp[c.Failles[i].CVE]; ok {
				c.Failles[i].Exploitee, c.Failles[i].Rancon = true, x.Rancon
				c.Exploites++
			}
		}
		sort.SliceStable(c.Failles, func(a, b int) bool {
			fa, fb := c.Failles[a], c.Failles[b]
			if fa.Exploitee != fb.Exploitee {
				return fa.Exploitee
			}
			if rangGravite(fa.Gravite) != rangGravite(fb.Gravite) {
				return rangGravite(fa.Gravite) > rangGravite(fb.Gravite)
			}
			if fa.Score != fb.Score {
				return fa.Score > fb.Score
			}
			return fa.CVE > fb.CVE // les plus récentes d'abord
		})
		out[k] = c
	}
	return out, rows.Err()
}

// Etat : pour Réglages › Interface : nombre de mises à jour connues,
// dernière vérification, dernière erreur.
type Etat struct {
	MisesAJour, Failles int
	Derniere            time.Time
	Erreur              string
	// Liste des failles exploitées (SPEC § 344).
	Exploitees   int
	ExploiteesLe time.Time
}

// LireEtat : résumé de la table.
func LireEtat(ctx context.Context, db *sql.DB) (Etat, error) {
	var e Etat
	var le sql.NullInt64
	if err := db.QueryRowContext(ctx, `SELECT count(*), max(verifie_le) FROM cve_paquets`).Scan(&e.MisesAJour, &le); err != nil {
		return e, err
	}
	if le.Valid && le.Int64 > 0 {
		e.Derniere = time.Unix(le.Int64, 0)
	}
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM cve_gravites`).Scan(&e.Failles); err != nil {
		return e, err
	}
	_ = db.QueryRowContext(ctx, `SELECT erreur FROM cve_paquets WHERE erreur != '' ORDER BY verifie_le DESC LIMIT 1`).Scan(&e.Erreur)
	var lue int64
	var erreur string
	if err := db.QueryRowContext(ctx, `SELECT lue_le, erreur, (SELECT count(*) FROM cve_exploitees) FROM cve_liste WHERE id = 1`).
		Scan(&lue, &erreur, &e.Exploitees); err == nil {
		if lue > 0 {
			e.ExploiteesLe = time.Unix(lue, 0)
		}
		if e.Erreur == "" && erreur != "" {
			e.Erreur = "liste des failles exploitées : " + erreur
		}
	}
	return e, nil
}

// Effacer : tout oublier (réglage décoché).
func Effacer(ctx context.Context, db *sql.DB) error {
	for _, q := range []string{`DELETE FROM cve_paquets`, `DELETE FROM cve_a_corriger`, `DELETE FROM cve_exploitees`, `DELETE FROM cve_liste`} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	_, err := db.ExecContext(ctx, `DELETE FROM cve_gravites`)
	return err
}
