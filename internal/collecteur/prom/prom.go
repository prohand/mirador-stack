// SPDX-License-Identifier: GPL-3.0-or-later

// Package prom : lecture d'exporteurs Prometheus du LAN par le collecteur
// (SPEC § 178). Un GET de la page /metrics (format texte 0.0.4, ou
// OpenMetrics lu de la même façon), séries envoyées sous le nom d'un
// équipement rattaché avec job = nom de l'exporteur.
//
// Lecteur du format texte écrit ici (~150 lignes) : la bibliothèque
// officielle (prometheus/common/expfmt) tirerait protobuf et une dizaine de
// paquets dans le collecteur, pour la même chose.
package prom

import (
	"bufio"
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/metrics"
	"mirador-stack/internal/collecteur/epingle"
	essais "mirador-stack/internal/sondes"
)

// tailleMax : page lue au plus (un exporteur de 2 000 séries fait ~200 Kio).
const tailleMax = 8 << 20

// controleLAN : contrôle de l'adresse jointe (remplacé dans les tests, dont
// le faux exporteur écoute sur la boucle locale).
var controleLAN = config.ControleLAN

// Erreurs repérables (motifs envoyés au serveur).
var (
	errJeton     = errors.New("exporteur : accès refusé (401)")
	errDroits    = errors.New("exporteur : accès interdit (403)")
	errEmpreinte = errors.New("certificat de l'exporteur différent de l'empreinte épinglée")
	errReponse   = errors.New("exporteur : page de métriques illisible ou trop grande")
	errSecret    = errors.New("jeton de l'exporteur non déchiffré par le serveur")
)

// Lecteur : un exporteur et son client HTTP.
type Lecteur struct {
	cfg    config.Exporteur
	http   *http.Client
	garder *regexp.Regexp
}

// Nouveau prépare la lecture : TLS 1.2 au moins, certificat vérifié ou
// épinglé, pas de proxy ni de redirection, adresse du LAN seulement.
func Nouveau(cfg config.Exporteur) *Lecteur {
	tlsCfg := epingle.Nouvelle(cfg.Empreinte, false, errEmpreinte).TLS()
	d := &net.Dialer{Timeout: 10 * time.Second, Control: controleLAN}
	l := &Lecteur{cfg: cfg, http: &http.Client{Timeout: 20 * time.Second,
		Transport: &http.Transport{Proxy: nil, DialContext: d.DialContext, TLSClientConfig: tlsCfg,
			MaxIdleConns: 1, IdleConnTimeout: 11 * time.Minute, DisableCompression: false},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	if cfg.Garder != "" {
		l.garder, _ = regexp.Compile("^(?:" + cfg.Garder + ")$") // déjà contrôlé par la configuration
	}
	return l
}

// Fermer : connexions rendues.
func (l *Lecteur) Fermer() { l.http.CloseIdleConnections() }

// Bilan : ce qu'une lecture a gardé.
type Bilan struct {
	Series, Coupees int
}

// Lire : une lecture ; les séries vont dans b.
func (l *Lecteur) Lire(ctx context.Context, b *metrics.Batch) (Bilan, error) {
	if strings.HasPrefix(l.cfg.Jeton, config.PrefixeSecretChiffre) {
		return Bilan{}, errSecret
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, l.cfg.Adresse, nil)
	if err != nil {
		return Bilan{}, err
	}
	r.Header.Set("Accept", "text/plain;version=0.0.4;q=1,application/openmetrics-text;version=1.0.0;q=0.5,*/*;q=0.1")
	r.Header.Set("User-Agent", "mirador-collector")
	if l.cfg.Jeton != "" {
		r.Header.Set("Authorization", "Bearer "+l.cfg.Jeton)
	}
	resp, err := l.http.Do(r)
	if err != nil {
		var u *url.Error // sans l'adresse complète : elle peut porter une clé (SPEC § 592)
		if errors.As(err, &u) {
			err = u.Err
		}
		return Bilan{}, fmt.Errorf("exporteur %s : %w", essais.CibleSansSecret(l.cfg.Adresse), err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return Bilan{}, errJeton
	case resp.StatusCode == http.StatusForbidden:
		return Bilan{}, errDroits
	case resp.StatusCode != http.StatusOK:
		return Bilan{}, fmt.Errorf("exporteur %s → HTTP %d", essais.CibleSansSecret(l.cfg.Adresse), resp.StatusCode)
	}
	return Analyser(io.LimitReader(resp.Body, tailleMax+1), b, l.garder, config.MaxSeriesExporteur)
}

// reNom : nom de métrique ou d'étiquette accepté (format classique).
var reNom = regexp.MustCompile(`^[a-zA-Z_:][a-zA-Z0-9_:]*$`)

// Analyser lit une page au format texte. garder (nil : tout) filtre les
// noms ; au-delà de max séries, le reste est compté comme coupé. Étiquettes
// « instance », « job », « site »… de l'exporteur renommées exported_…
// (comme Prometheus) : les nôtres priment. Horodatages de la
// page ignorés (heure de la lecture).
func Analyser(r io.Reader, b *metrics.Batch, garder *regexp.Regexp, max int) (Bilan, error) {
	var bl Bilan
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20) // une ligne : 1 Mio au plus
	lu := 0
	var etq [metrics.MaxLabels]metrics.Label
	for sc.Scan() {
		ligne := sc.Bytes()
		lu += len(ligne) + 1
		if lu > tailleMax {
			return bl, errReponse
		}
		s := strings.TrimSpace(string(ligne))
		if s == "" || s[0] == '#' {
			continue // commentaires, # HELP, # TYPE, # EOF
		}
		nom, etiquettes, trop, valeur, err := analyserLigne(s, etq[:0])
		if err != nil {
			return bl, fmt.Errorf("%w : %v", errReponse, err)
		}
		if reserve(nom) || garder != nil && !garder.MatchString(nom) {
			continue
		}
		// Nom trop long (refusé par le serveur au-delà de 256) : coupé.
		if bl.Series >= max || trop || len(nom) > 200 {
			bl.Coupees++
			continue
		}
		b.Add(nom, valeur, etiquettes...)
		bl.Series++
	}
	if err := sc.Err(); err != nil {
		return bl, fmt.Errorf("%w : %v", errReponse, err)
	}
	return bl, nil
}

// reserve : noms que l'exporteur ne peut pas envoyer, réservés aux séries
// produites par mirador (sinon un exporteur pourrait imiter « up » ou une
// série d'alerte interne).
func reserve(nom string) bool {
	return nom == "up" || strings.HasPrefix(nom, "mirador_")
}

// analyserLigne : « nom{a="x",b="y"} valeur [horodatage] [# exemplaire] ».
// trop : plus de MaxLabels étiquettes, ou étiquettes que le serveur
// refuserait (série à couper).
func analyserLigne(s string, etq []metrics.Label) (nom string, _ []metrics.Label, trop bool, v float64, err error) {
	i := strings.IndexAny(s, "{ \t")
	if i <= 0 {
		return "", nil, false, 0, errors.New("ligne sans valeur")
	}
	nom = s[:i]
	if !reNom.MatchString(nom) {
		return "", nil, false, 0, errors.New("nom de métrique invalide")
	}
	reste := s[i:]
	if reste[0] == '{' {
		etq, reste, trop, err = analyserEtiquettes(nom, reste[1:], etq)
		if err != nil {
			return "", nil, false, 0, err
		}
	}
	champs := strings.Fields(reste)
	if len(champs) == 0 {
		return "", nil, false, 0, errors.New("valeur absente")
	}
	if v, err = valeur(champs[0]); err != nil {
		return "", nil, false, 0, err
	}
	return nom, etq, trop, v, nil
}

// analyserEtiquettes lit « a="x",b="y"} » (accolade ouvrante déjà lue).
func analyserEtiquettes(metrique, s string, etq []metrics.Label) ([]metrics.Label, string, bool, error) {
	trop := false
	var aRenommer [metrics.MaxLabels]bool // étiquettes au nom pris par le serveur
	for {
		s = strings.TrimLeft(s, " \t,")
		if s == "" {
			return nil, "", false, errors.New("étiquettes non fermées")
		}
		if s[0] == '}' {
			return etq, s[1:], renommer(etq, aRenommer[:]) || trop, nil
		}
		eg := strings.IndexByte(s, '=')
		if eg <= 0 {
			return nil, "", false, errors.New("étiquette sans valeur")
		}
		nom := strings.TrimSpace(s[:eg])
		s = strings.TrimLeft(s[eg+1:], " \t")
		if !reNom.MatchString(nom) || s == "" || s[0] != '"' {
			return nil, "", false, errors.New("étiquette invalide")
		}
		val, n, err := lireChaine(s[1:])
		if err != nil {
			return nil, "", false, err
		}
		s = s[1+n:]
		if strings.HasPrefix(nom, "__") {
			continue // étiquettes internes : jamais reprises
		}
		if etiquetteInutile(metrique, nom) {
			continue
		}
		// Valeur nettoyée (UTF-8 valide, sans caractère de contrôle, 256
		// octets au plus), comme pour UniFi et Leazone.
		if val = metrics.Propre(val, 256); val == "" {
			continue // étiquette vide = absente
		}
		// « : » : permis dans un nom de métrique, refusé par le serveur dans un
		// nom d'étiquette.
		if len(etq) >= metrics.MaxLabels || len(nom) > 200 || strings.Contains(nom, ":") {
			trop = true // série coupée
			continue
		}
		aRenommer[len(etq)] = etiquettesServeur[nom]
		etq = append(etq, metrics.L(nom, val))
	}
}

// etiquetteInutile (SPEC § 431) : étiquettes sans intérêt des exporteurs Redis
// et MongoDB. Redis en met quatorze sur sa série de version, dont le numéro du
// processus : elle serait coupée, et changerait à chaque redémarrage. MongoDB
// met l'état du membre partout : à chaque bascule, toutes les séries
// changeraient de nom.
func etiquetteInutile(metrique, nom string) bool {
	switch {
	case metrique == "redis_instance_info":
		return nom != "redis_version" && nom != "valkey_version" && nom != "role" && nom != "redis_mode" && nom != "maxmemory_policy"
	case strings.HasPrefix(metrique, "mongodb_"):
		switch nom {
		case "cl_id", "cl_role", "cluster_role", "rs_nm", "rs_state", "member_state":
			return true
		}
	}
	return false
}

// renommer : « instance » devient « exported_instance ». Si l'exporteur
// envoie déjà ce nom (passerelle, fédération), le préfixe est répété jusqu'à
// un nom libre, comme Prometheus : deux étiquettes du même nom faisaient
// refuser la série par le serveur, sans que le collecteur le compte (revue
// du 25/12, n° 56). Vrai : série à couper (la même étiquette écrite deux
// fois par l'exporteur, ou nom trop long).
func renommer(etq []metrics.Label, aRenommer []bool) (couper bool) {
	pris := func(nom string, sauf int) bool {
		for i := range etq {
			if i != sauf && etq[i].Name == nom {
				return true
			}
		}
		return false
	}
	for i := range etq {
		if pris(etq[i].Name, i) {
			return true
		}
	}
	for i := range etq {
		if !aRenommer[i] {
			continue
		}
		nom := "exported_" + etq[i].Name
		for pris(nom, i) {
			nom = "exported_" + nom
		}
		etq[i].Name = nom
		couper = couper || len(nom) > 200
	}
	return couper
}

// etiquettesServeur : posées par le collecteur ou le serveur (qui les
// remplace) ; celles de l'exporteur sont gardées sous « exported_… ».
var etiquettesServeur = map[string]bool{"instance": true, "job": true, "site": true, "env": true, "groupe": true, "collecteur": true}

// lireChaine : valeur entre guillemets (échappements \\ \" \n) ; renvoie
// la valeur et le nombre d'octets lus, guillemet fermant compris.
func lireChaine(s string) (string, int, error) {
	var sb strings.Builder
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '"':
			if sb.Len() > 1024 {
				return "", 0, errors.New("valeur d'étiquette trop longue")
			}
			return sb.String(), i + 1, nil
		case '\\':
			if i+1 >= len(s) {
				return "", 0, errors.New("échappement incomplet")
			}
			i++
			switch s[i] {
			case 'n':
				sb.WriteByte('\n')
			default:
				sb.WriteByte(s[i])
			}
		default:
			sb.WriteByte(c)
		}
	}
	return "", 0, errors.New("valeur d'étiquette non fermée")
}

func valeur(s string) (float64, error) {
	switch s {
	case "+Inf", "Inf":
		return math.Inf(1), nil
	case "-Inf":
		return math.Inf(-1), nil
	case "NaN":
		return math.NaN(), nil
	}
	return strconv.ParseFloat(s, 64)
}

// Motifs d'échec envoyés au serveur (liste fermée, comme pour Leazone ;
// jamais le texte de l'erreur).
func Motif(err error) string {
	var dns *net.DNSError
	var nom x509.HostnameError
	var autorite x509.UnknownAuthorityError
	var invalide x509.CertificateInvalidError
	var ne net.Error
	switch {
	case err == nil:
		return ""
	case errors.Is(err, errSecret):
		return "secret"
	case errors.Is(err, errJeton):
		return "jeton"
	case errors.Is(err, errDroits):
		return "droits"
	case errors.Is(err, errEmpreinte):
		return "empreinte"
	case errors.Is(err, errReponse):
		return "reponse"
	case errors.As(err, &dns):
		return "dns"
	case errors.As(err, &nom):
		return "certificat_nom"
	case errors.As(err, &autorite), errors.As(err, &invalide):
		return "certificat"
	case strings.Contains(err.Error(), "hors du LAN refusée"):
		return "hors_lan"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "refuse"
	case errors.As(err, &ne) && ne.Timeout():
		return "injoignable"
	case errors.Is(err, syscall.EHOSTUNREACH), errors.Is(err, syscall.ENETUNREACH):
		return "injoignable"
	case strings.Contains(err.Error(), "→ HTTP "):
		return "http"
	}
	return "autre"
}

// Tourner : une lecture par intervalle jusqu'à l'arrêt de ctx. Chaque lot
// porte instance = équipement, job = nom de l'exporteur, plus :
// up (1 / 0), mirador_exporteur_series (gardées), mirador_exporteur_series_coupees,
// mirador_exporteur_duree_secondes et, en échec, mirador_releve_erreur{motif}.
func Tourner(ctx context.Context, cfg config.Exporteur, envoyer func(*metrics.Batch), journal *slog.Logger) {
	intervalle := time.Duration(cfg.Intervalle)
	if intervalle == 0 {
		intervalle = config.IntervalleExporteurDefaut
	}
	l := Nouveau(cfg)
	defer l.Fermer()
	t := time.NewTicker(intervalle)
	defer t.Stop()
	dernier := ""
	for {
		// Un tour par appel : le lot (~600 Kio pour 2 000 séries) est lâché
		// dès son envoi, pas gardé jusqu'au tour suivant.
		if !tour(ctx, cfg, l, intervalle, envoyer, journal, &dernier) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// tour : une lecture et son envoi ; faux si coupée par l'arrêt.
func tour(ctx context.Context, cfg config.Exporteur, l *Lecteur, intervalle time.Duration, envoyer func(*metrics.Batch),
	journal *slog.Logger, dernier *string) bool {
	debut := time.Now()
	b := metrics.NewBatch(256, []metrics.Label{metrics.L("instance", cfg.Machine), metrics.L("job", cfg.Nom)})
	b.Reset(debut.UnixMilli())
	lctx, fin := context.WithTimeout(ctx, min(intervalle, 20*time.Second))
	bl, err := l.Lire(lctx, b)
	fin()
	if err != nil && ctx.Err() != nil {
		return false // coupé par l'arrêt : pas de faux « up=0 »
	}
	up := 1.0
	texte := ""
	if err != nil {
		// Lecture en échec : rien de la page n'est gardé (lot partiel).
		b.Reset(debut.UnixMilli())
		bl = Bilan{}
		up = 0
		b.Add("mirador_releve_erreur", float64(time.Now().Unix()), metrics.L("motif", Motif(err)))
		texte = err.Error()
	} else if bl.Coupees > 0 {
		texte = "coupées"
	}
	if texte != "" && texte != *dernier && journal != nil {
		if err != nil {
			journal.Warn("exporteur : lecture en échec", "exporteur", cfg.Nom, "equipement", cfg.Machine, "erreur", err)
		} else {
			journal.Warn("exporteur : séries coupées (trop nombreuses ou trop d'étiquettes)", "exporteur", cfg.Nom,
				"equipement", cfg.Machine, "gardees", bl.Series, "coupees", bl.Coupees)
		}
	}
	*dernier = texte
	b.Add("up", up)
	b.Add("mirador_exporteur_series", float64(bl.Series))
	b.Add("mirador_exporteur_series_coupees", float64(bl.Coupees))
	b.Add("mirador_exporteur_duree_secondes", time.Since(debut).Seconds())
	envoyer(b)
	return true
}
