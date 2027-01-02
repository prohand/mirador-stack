// SPDX-License-Identifier: GPL-3.0-or-later

// Package imagesdocker dit si une version plus récente de l'image d'un
// conteneur est publiée sous la même étiquette (SPEC § 400) : « nginx:1.29 »
// reconstruite avec des failles corrigées, « :latest » qui a bougé…
//
// Une fois par jour, le serveur demande au registre de chaque image (Docker
// Hub, ghcr.io…) l'empreinte publiée, sans compte et sans rien télécharger,
// et la compare à celle qui tourne. Décoché par défaut : le nom des images
// sort du serveur.
package imagesdocker

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/heuresure"
)

const (
	rythme      = 24 * time.Hour
	apresErreur = 6 * time.Hour
	apresRefus  = 7 * 24 * time.Hour // image privée, ou faite chez vous
	parTour     = 4                  // images par minute
	maxImages   = 300
	tailleMax   = 4 << 20
	cleResultat = "images.resultats"
	pasPubliee  = "pas publique, ou construite chez vous"

	exprImages = `max by (instance, name, image, image_id) (last_over_time(node_docker_container_info{image_id!=""}[15m]))`
	exprUname  = `max by (instance, machine) (last_over_time(node_uname_info[1h]))`
)

// Lecteur : requêtes instantanées sur les métriques.
type Lecteur interface {
	Instant(ctx context.Context, expr string, t time.Time) ([]alertes.Echantillon, error)
}

// Conteneur : une image qui tourne.
type Conteneur struct{ Machine, Nom, Image, ID, Arch string }

// Publiee : ce que le registre annonce pour une image.
type Publiee struct {
	Le     int64  `json:"le,omitempty"` // dernière réponse
	Essai  int64  `json:"essai"`
	Erreur string `json:"erreur,omitempty"`
	// Empreinte de l'étiquette : si elle n'a pas bougé, rien d'autre n'est
	// demandé.
	Empreinte string `json:"empreinte,omitempty"`
	// Connues : empreintes qui valent « à jour », toutes architectures. Selon
	// son réglage, Docker annonce celle de la liste, du manifeste ou de la
	// configuration.
	Connues []string `json:"connues,omitempty"`
	// Archs : architectures dont la configuration a été lue.
	Archs []string `json:"archs,omitempty"`
}

// Etats d'un conteneur.
const (
	Inconnu = iota
	AJour
	Ancienne
)

// Etat : compare l'image qui tourne à celle publiée.
func (p Publiee) Etat(c Conteneur) int {
	switch {
	case p.Le == 0 || c.ID == "":
		return Inconnu
	case slices.Contains(p.Connues, c.ID):
		return AJour
	case !slices.Contains(p.Archs, c.Arch) && !slices.Contains(p.Archs, "*"):
		return Inconnu
	}
	return Ancienne
}

// EnPanne : le registre n'a pas répondu. Une image privée, ou construite chez
// vous, n'est pas une panne.
func (p Publiee) EnPanne() bool { return p.Erreur != "" && p.Erreur != pasPubliee }

// Suivi : la boucle.
type Suivi struct {
	DB      *sql.DB
	Lecteur Lecteur
	Journal *slog.Logger
	Client  *http.Client

	mu     sync.Mutex
	verrou sync.Mutex
	force  bool
}

// Demander : tout est revu dans les minutes qui suivent.
func (s *Suivi) Demander() {
	s.verrou.Lock()
	s.force = true
	s.verrou.Unlock()
}

// Boucle : rien n'est demandé tant que le réglage est décoché.
func (s *Suivi) Boucle(ctx context.Context, active func() bool) {
	tic := time.NewTicker(time.Minute)
	defer tic.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tic.C:
		}
		if !active() {
			continue
		}
		if err := s.Tour(ctx, heuresure.Maintenant(), active); err != nil && ctx.Err() == nil {
			s.Journal.Warn("images Docker", "erreur", err)
		}
	}
}

// Conteneurs : images qui tournent, avec l'architecture de leur machine.
func Conteneurs(ctx context.Context, l Lecteur, t time.Time) ([]Conteneur, error) {
	es, err := l.Instant(ctx, exprImages, t)
	if err != nil {
		return nil, err
	}
	if len(es) == 0 {
		return nil, nil
	}
	us, err := l.Instant(ctx, exprUname, t)
	if err != nil {
		return nil, err
	}
	archs := map[string]string{}
	for _, u := range us {
		archs[u.Etiquettes.Get("instance")] = archDe(u.Etiquettes.Get("machine"))
	}
	var out []Conteneur
	for _, e := range es {
		m := e.Etiquettes.Get("instance")
		out = append(out, Conteneur{Machine: m, Nom: e.Etiquettes.Get("name"), Image: e.Etiquettes.Get("image"), ID: e.Etiquettes.Get("image_id"), Arch: archs[m]})
	}
	return out, nil
}

// archDe : nom du noyau → nom de Docker.
func archDe(m string) string {
	switch {
	case m == "x86_64":
		return "amd64"
	case m == "aarch64":
		return "arm64"
	case strings.HasPrefix(m, "arm"):
		return "arm"
	case m == "i686", m == "i386":
		return "386"
	}
	return m
}

// Tour : quelques images par passage, celles qui attendent depuis le plus
// longtemps d'abord.
func (s *Suivi) Tour(ctx context.Context, t time.Time, active func() bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.verrou.Lock()
	force := s.force
	s.force = false
	s.verrou.Unlock()
	tout, err := Lire(ctx, s.DB)
	if err != nil {
		return err
	}
	cs, err := Conteneurs(ctx, s.Lecteur, t)
	if err != nil {
		return err
	}
	machines := map[string][]string{} // image → machines qui s'en servent
	for _, c := range cs {
		if _, ok := Decouper(c.Image); ok && !slices.Contains(machines[c.Image], c.Machine) {
			machines[c.Image] = append(machines[c.Image], c.Machine)
		}
	}
	archs := map[string][]string{}
	for _, i := range partager(slices.Sorted(maps.Keys(machines)), machines, maxImages) {
		archs[i] = []string{}
	}
	for _, c := range cs {
		if archs[c.Image] != nil {
			if c.Arch != "" && !slices.Contains(archs[c.Image], c.Arch) {
				archs[c.Image] = append(archs[c.Image], c.Arch)
			}
		}
	}
	change := false
	for i, p := range tout {
		switch {
		case archs[i] == nil && t.Sub(time.Unix(max(p.Le, p.Essai), 0)) > apresRefus+rythme: // plus aucun conteneur depuis longtemps
			delete(tout, i)
			change = true
		case force && t.Sub(time.Unix(p.Essai, 0)) > 10*time.Minute:
			p.Essai = 0
			tout[i] = p
			change = true
		}
	}
	// Une machine qui change sans cesse d'images ne fait pas grossir la liste :
	// les plus anciennes, sans conteneur, partent en premier.
	if trop := len(tout) - 2*maxImages; trop > 0 {
		var vieilles []string
		for i := range tout {
			if archs[i] == nil {
				vieilles = append(vieilles, i)
			}
		}
		slices.SortFunc(vieilles, func(a, b string) int { return cmp.Or(cmp.Compare(tout[a].Essai, tout[b].Essai), cmp.Compare(a, b)) })
		for _, i := range vieilles[:min(trop, len(vieilles))] {
			delete(tout, i)
			change = true
		}
	}
	var dues []string
	for i, a := range archs {
		if due(tout[i], a, t) {
			dues = append(dues, i)
		}
	}
	slices.SortFunc(dues, func(a, b string) int { return cmp.Or(cmp.Compare(tout[a].Essai, tout[b].Essai), cmp.Compare(a, b)) })
	for _, i := range partager(dues, machines, parTour) {
		p := tout[i]
		n, err := s.publiee(ctx, i, p, archs[i])
		if ctx.Err() != nil {
			return ctx.Err()
		}
		n.Essai = t.Unix()
		if n.Erreur = ""; err != nil {
			n = p
			n.Essai, n.Erreur = t.Unix(), err.Error()
		} else {
			n.Le = t.Unix()
		}
		tout[i] = n
		change = true
	}
	if !change || !active() { // décoché pendant la lecture : tout a été effacé
		return nil
	}
	return ecrire(ctx, s.DB, tout, t)
}

// partager : n images au plus, chaque machine à son tour, dans l'ordre donné. Une
// machine qui en annonce des centaines ne prend pas la place des autres
// (SPEC § 625, comme les mises à jour du package cve).
func partager(images []string, machines map[string][]string, n int) []string {
	if len(images) <= n {
		return images
	}
	files, noms := map[string][]string{}, []string{}
	for _, i := range images {
		for _, m := range machines[i] {
			if files[m] == nil {
				noms = append(noms, m)
			}
			files[m] = append(files[m], i)
		}
	}
	out, prises := make([]string, 0, n), map[string]bool{}
	for avance := true; avance; {
		avance = false
		for _, m := range noms {
			f := files[m]
			for len(f) > 0 && prises[f[0]] {
				f = f[1:]
			}
			if len(f) > 0 {
				if len(out) == n {
					return out
				}
				prises[f[0]], avance = true, true
				out = append(out, f[0])
				f = f[1:]
			}
			files[m] = f
		}
	}
	return out
}

func due(p Publiee, archs []string, t time.Time) bool {
	attente := rythme
	switch p.Erreur {
	case "":
		// Conteneur sur une autre architecture : à lire sans attendre demain.
		if p.Le > 0 && !slices.Contains(p.Archs, "*") && slices.ContainsFunc(archs, func(a string) bool { return !slices.Contains(p.Archs, a) }) {
			attente = time.Hour
		}
	case pasPubliee:
		attente = apresRefus
	default:
		attente = apresErreur
	}
	// Essai daté du futur (l'heure du serveur a été fausse) : à refaire.
	depuis := t.Sub(time.Unix(p.Essai, 0))
	return depuis >= attente || depuis < -time.Hour
}

// --- Registre ----------------------------------------------------------------------

// Reference : « nginx:1.29 » → registre, dépôt et étiquette.
type Reference struct{ Registre, Depot, Etiquette string }

var (
	reRegistre  = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)
	reDepot     = regexp.MustCompile(`^[a-z0-9]+([._-]+[a-z0-9]+)*(/[a-z0-9]+([._-]+[a-z0-9]+)*)*$`)
	reEtiquette = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)
	reEmpreinte = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
)

// Decouper : faux si l'image ne se compare pas : figée par son empreinte
// (« @sha256:… »), étiquette partie sur une autre image, registre interne
// (sans point, avec un port, ou une adresse IP).
func Decouper(image string) (r Reference, ok bool) {
	if len(image) >= 200 || strings.Contains(image, "@") || strings.HasPrefix(image, "sha256:") {
		return r, false
	}
	r.Registre, r.Depot = "registry-1.docker.io", image
	if tete, suite, coupe := strings.Cut(image, "/"); coupe && (strings.ContainsAny(tete, ".:") || tete == "localhost") {
		r.Registre, r.Depot = tete, suite
		if tete == "docker.io" || tete == "index.docker.io" {
			r.Registre = "registry-1.docker.io"
		}
	}
	r.Etiquette = "latest"
	if i := strings.LastIndexByte(r.Depot, ':'); i >= 0 {
		r.Depot, r.Etiquette = r.Depot[:i], r.Depot[i+1:]
	}
	if r.Registre == "registry-1.docker.io" && !strings.Contains(r.Depot, "/") {
		r.Depot = "library/" + r.Depot
	}
	return r, reRegistre.MatchString(r.Registre) && net.ParseIP(r.Registre) == nil && reDepot.MatchString(r.Depot) && reEtiquette.MatchString(r.Etiquette)
}

const (
	accepter = "application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.list.v2+json, " +
		"application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json"
)

// manifeste : liste par architecture (Manifests), ou une seule image (Config).
type manifeste struct {
	Manifests []struct {
		Digest   string `json:"digest"`
		Platform struct {
			Arch string `json:"architecture"`
			OS   string `json:"os"`
		} `json:"platform"`
	} `json:"manifests"`
	Config struct {
		Digest string `json:"digest"`
	} `json:"config"`
}

// publiee : l'étiquette a-t-elle bougé ? Si oui, lit les empreintes des
// architectures présentes dans le parc.
func (s *Suivi) publiee(ctx context.Context, image string, avant Publiee, archs []string) (Publiee, error) {
	r, _ := Decouper(image)
	jeton := ""
	_, empreinte, err := s.manifeste(ctx, r, http.MethodHead, r.Etiquette, &jeton)
	if err != nil {
		return avant, err
	}
	manque := slices.ContainsFunc(archs, func(a string) bool { return !slices.Contains(avant.Archs, a) })
	if empreinte != "" && empreinte == avant.Empreinte && (!manque || slices.Contains(avant.Archs, "*")) {
		return avant, nil
	}
	m, empreinte, err := s.manifeste(ctx, r, http.MethodGet, r.Etiquette, &jeton)
	if err != nil {
		return avant, err
	}
	p := Publiee{Empreinte: empreinte}
	noter := func(e string) {
		if reEmpreinte.MatchString(e) && !slices.Contains(p.Connues, e) {
			p.Connues = append(p.Connues, e)
		}
	}
	noter(empreinte)
	if len(m.Manifests) == 0 { // une seule architecture : vaut pour toutes
		noter(m.Config.Digest)
		p.Archs = []string{"*"}
		return p, nil
	}
	lus := 0
	for _, x := range m.Manifests {
		if x.Platform.OS != "linux" || !slices.Contains(archs, x.Platform.Arch) || !reEmpreinte.MatchString(x.Digest) {
			continue
		}
		if lus++; lus > 6 { // arm v5, v6, v7…
			break
		}
		noter(x.Digest)
		y, _, err := s.manifeste(ctx, r, http.MethodGet, x.Digest, &jeton)
		if err != nil {
			return avant, err
		}
		noter(y.Config.Digest)
		if !slices.Contains(p.Archs, x.Platform.Arch) {
			p.Archs = append(p.Archs, x.Platform.Arch)
		}
	}
	return p, nil
}

func (s *Suivi) manifeste(ctx context.Context, r Reference, methode, version string, jeton *string) (m manifeste, empreinte string, err error) {
	adresse := "https://" + r.Registre + "/v2/" + r.Depot + "/manifests/" + version
	for essai := range 2 {
		rep, err := s.demander(ctx, methode, adresse, *jeton)
		if err != nil {
			return m, "", errors.New("pas de réponse de " + r.Registre)
		}
		b, errL := io.ReadAll(io.LimitReader(rep.Body, tailleMax))
		_ = rep.Body.Close()
		switch {
		case rep.StatusCode == http.StatusUnauthorized && essai == 0:
			if *jeton, err = s.jeton(ctx, r, rep.Header.Get("WWW-Authenticate")); err != nil {
				return m, "", err
			}
			continue
		case rep.StatusCode == http.StatusUnauthorized, rep.StatusCode == http.StatusForbidden, rep.StatusCode == http.StatusNotFound:
			return m, "", errors.New(pasPubliee)
		case rep.StatusCode == http.StatusTooManyRequests:
			return m, "", errors.New("trop de demandes, dit " + r.Registre)
		case rep.StatusCode != http.StatusOK:
			return m, "", fmt.Errorf("réponse %d de %s", rep.StatusCode, r.Registre)
		case errL != nil:
			return m, "", errors.New("réponse coupée de " + r.Registre)
		}
		if empreinte = rep.Header.Get("Docker-Content-Digest"); !reEmpreinte.MatchString(empreinte) {
			empreinte = ""
		}
		if methode == http.MethodGet && json.Unmarshal(b, &m) != nil {
			return m, "", errors.New("réponse illisible de " + r.Registre)
		}
		return m, empreinte, nil
	}
	return m, "", errors.New(pasPubliee)
}

func (s *Suivi) demander(ctx context.Context, methode, adresse, jeton string) (*http.Response, error) {
	q, err := http.NewRequestWithContext(ctx, methode, adresse, nil)
	if err != nil {
		return nil, err
	}
	q.Header.Set("Accept", accepter)
	q.Header.Set("User-Agent", "mirador-stack")
	if jeton != "" {
		q.Header.Set("Authorization", "Bearer "+jeton)
	}
	return s.Client.Do(q)
}

var reDefi = regexp.MustCompile(`([a-z]+)="([^"]*)"`)

// jeton : accès anonyme en lecture, demandé à l'adresse que le registre
// indique. En https seulement ; le client refuse les adresses internes.
func (s *Suivi) jeton(ctx context.Context, r Reference, defi string) (string, error) {
	p := map[string]string{}
	for _, x := range reDefi.FindAllStringSubmatch(defi, -1) {
		p[x[1]] = x[2]
	}
	u, err := url.Parse(p["realm"])
	if err != nil || !strings.HasPrefix(defi, "Bearer ") || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return "", errors.New(pasPubliee) // demande un vrai compte
	}
	u.RawQuery = url.Values{"service": {p["service"]}, "scope": {"repository:" + r.Depot + ":pull"}}.Encode()
	rep, err := s.demander(ctx, http.MethodGet, u.String(), "")
	if err != nil {
		return "", errors.New("pas de réponse de " + r.Registre)
	}
	defer rep.Body.Close()
	if rep.StatusCode == http.StatusTooManyRequests || rep.StatusCode >= 500 {
		return "", fmt.Errorf("réponse %d de %s", rep.StatusCode, r.Registre)
	}
	var j struct {
		Token  string `json:"token"`
		Access string `json:"access_token"`
	}
	if rep.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(rep.Body, 64<<10)).Decode(&j) != nil || j.Token+j.Access == "" {
		return "", errors.New(pasPubliee)
	}
	return cmp.Or(j.Token, j.Access), nil
}

// --- Résultats ---------------------------------------------------------------------

// Lire : ce que les registres ont répondu, par image.
func Lire(ctx context.Context, db *sql.DB) (map[string]Publiee, error) {
	out := map[string]Publiee{}
	var brut string
	err := db.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, cleResultat).Scan(&brut)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	return out, json.Unmarshal([]byte(brut), &out)
}

func ecrire(ctx context.Context, db *sql.DB, m map[string]Publiee, t time.Time) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, ?, 'mirador')
		ON CONFLICT(cle) DO UPDATE SET valeur = excluded.valeur, modifie_le = excluded.modifie_le`, cleResultat, string(b), t.Unix())
	return err
}

// Effacer : réglage décoché.
func Effacer(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, `DELETE FROM reglages WHERE cle = ?`, cleResultat)
	return err
}
