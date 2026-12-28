// SPDX-License-Identifier: GPL-3.0-or-later

package collect

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/metrics"
	"mirador-stack/internal/collecteur/prom"
)

// Bases de données sous Docker (SPEC § 423). Deux choses :
//
//   - les conteneurs PostgreSQL, MySQL, MariaDB, Redis, Valkey et MongoDB sont
//     reconnus à leur image et signalés (node_docker_container_database_info) ;
//   - un conteneur « exporteur » (postgres_exporter, mysqld_exporter,
//     redis_exporter, mongodb_exporter ; SPEC § 431) est lu directement sur le réseau interne de Docker : ni port ouvert, ni
//     collecteur, ni réglage.
//
// L'agent ne se connecte jamais à une base et n'en connaît aucun mot de passe.
// La lecture se fait à part (Tourner) : un exporteur lent ne retarde pas les
// autres relevés.

const (
	// EtiquetteBase : posée sur l'exporteur, elle dit quelle base il lit
	// (nom du conteneur) ; « non » : cet exporteur n'est pas lu par l'agent.
	EtiquetteBase = "mirador.base"

	maxExporteursDocker = 20
	maxBasesDocker      = 80
	maxSeriesBase       = 500
	tailleMaxBase       = 4 << 20
	delaiBase           = 10 * time.Second
	rythmeBases         = time.Minute
)

// familleBase : une sorte de base, son exporteur et les séries gardées.
type familleBase struct {
	moteur string
	port   int
	garder *regexp.Regexp
}

var (
	famillePostgres = &familleBase{"postgres", 9187, regexp.MustCompile("^(?:" + config.GarderPostgres + ")$")}
	familleMySQL    = &familleBase{"mysql", 9104, regexp.MustCompile("^(?:" + config.GarderMySQL + ")$")}
	familleRedis    = &familleBase{"redis", 9121, regexp.MustCompile("^(?:" + config.GarderRedis + ")$")}
	familleMongo    = &familleBase{"mongodb", 9216, regexp.MustCompile("^(?:" + config.GarderMongo + ")$")}

	// Moteur d'une base → ce qui la lit.
	famillesMoteur = map[string]*familleBase{"postgres": famillePostgres, "mysql": familleMySQL, "mariadb": familleMySQL,
		"redis": familleRedis, "valkey": familleRedis, "mongodb": familleMongo}

	reExporteurPostgres = regexp.MustCompile(`^(prometheus-)?postgres(ql)?[-_]exporter$`)
	reExporteurMySQL    = regexp.MustCompile(`^(prometheus-)?(mysqld?|mariadb)[-_]exporter$`)
	reExporteurRedis    = regexp.MustCompile(`^(prometheus-)?(redis|valkey)[-_]exporter$`)
	reExporteurMongo    = regexp.MustCompile(`^(prometheus-)?mongo(db)?[-_]exporter$`)
	reImagePostgres     = regexp.MustCompile(`^(postgres(ql)?(-(repmgr|ha))?|postgis|timescaledb(-ha)?|pgvector|pgvecto-rs|vchord-postgres|vectorchord-postgres)$`)
	reImageMySQL        = regexp.MustCompile(`^(mysql(-server)?|percona(-server)?)$`)
	reImageMariaDB      = regexp.MustCompile(`^mariadb(-galera)?$`)
	reImageRedis        = regexp.MustCompile(`^(redis(-stack(-server)?|-cluster)?|keydb)$`)
	reImageValkey       = regexp.MustCompile(`^valkey(-bundle|-cluster)?$`)
	reImageMongo        = regexp.MustCompile(`^(mongo(db)?|mongodb-(community|enterprise)-server|percona-server-mongodb)$`)
)

// nomImage : dernier morceau du nom d'une image, sans version ni empreinte
// (« quay.io/x/postgres-exporter:v0.21 » → « postgres-exporter »).
func nomImage(image string) string {
	image, _, _ = strings.Cut(image, "@")
	image = image[strings.LastIndexByte(image, '/')+1:]
	image, _, _ = strings.Cut(image, ":")
	return strings.ToLower(image)
}

// exporteurDe : l'image est un exporteur de cette famille (nil : non).
func exporteurDe(image string) *familleBase {
	switch n := nomImage(image); {
	case reExporteurPostgres.MatchString(n):
		return famillePostgres
	case reExporteurMySQL.MatchString(n):
		return familleMySQL
	case reExporteurRedis.MatchString(n):
		return familleRedis
	case reExporteurMongo.MatchString(n):
		return familleMongo
	}
	return nil
}

// moteurDe : l'image est une base (« postgres », « mysql », « redis »…).
func moteurDe(image string) string {
	switch n := nomImage(image); {
	case reImagePostgres.MatchString(n):
		return "postgres"
	case reImageMySQL.MatchString(n):
		return "mysql"
	case reImageMariaDB.MatchString(n):
		return "mariadb"
	case reImageRedis.MatchString(n):
		return "redis"
	case reImageValkey.MatchString(n):
		return "valkey"
	case reImageMongo.MatchString(n):
		return "mongodb"
	}
	return ""
}

// conteneurBase : ce que le relevé Docker retient d'un conteneur (base ou
// exporteur) pour les relier ensuite.
type conteneurBase struct {
	id, nom, projet, image string
	marche                 bool
	mode                   string // réseau : « bridge », « host », « container:… »
	reseaux                []string
	adresses               []string // une par réseau, dans le même ordre
	publies                []string // ports publiés de l'exporteur, « 127.0.0.1:9187 »
	etiquette              string
	famille                *familleBase // exporteur
	moteur                 string       // base
}

// cibleBase : un exporteur à lire.
type cibleBase struct {
	job      string
	famille  *familleBase
	adresses []string // essayées dans l'ordre
}

// noterBase range un conteneur s'il s'agit d'une base ou d'un exporteur.
func noterBase(l []conteneurBase, nom string, c conteneurListe, det conteneurDetail) []conteneurBase {
	image := det.Config.Image // nom demandé : c.Image devient une empreinte après un « pull »
	if image == "" {
		image = c.Image
	}
	x := conteneurBase{id: c.ID, nom: nom, projet: c.Labels["com.docker.compose.project"], image: image, marche: c.State == "running",
		mode: det.HostConfig.NetworkMode, etiquette: strings.TrimSpace(c.Labels[EtiquetteBase]), famille: exporteurDe(image)}
	if x.famille == nil {
		if x.moteur = moteurDe(image); x.moteur == "" {
			return l
		}
	}
	for r := range det.NetworkSettings.Networks {
		x.reseaux = append(x.reseaux, r)
	}
	slices.Sort(x.reseaux)
	for _, r := range x.reseaux {
		n := det.NetworkSettings.Networks[r]
		a := n.IPAddress
		if a == "" {
			a = n.GlobalIPv6Address
		}
		x.adresses = append(x.adresses, a)
	}
	if x.famille != nil {
		for _, p := range c.Ports {
			if p.PrivatePort != x.famille.port || p.PublicPort <= 0 || p.Type != "tcp" {
				continue
			}
			ip := p.IP
			if a, err := netip.ParseAddr(ip); err != nil || a.IsUnspecified() {
				ip = "127.0.0.1"
			}
			if h := net.JoinHostPort(ip, strconv.Itoa(p.PublicPort)); !slices.Contains(x.publies, h) {
				x.publies = append(x.publies, h)
			}
		}
	}
	return append(l, x)
}

// relierBases : quel exporteur lit quelle base. D'abord l'étiquette
// mirador.base ; sinon la seule base possible du même projet Compose, puis la
// seule base sur un réseau commun. Dans le doute, l'exporteur garde son nom.
func relierBases(l []conteneurBase) (cibles []cibleBase, exporteurs map[string]string) {
	exporteurs = map[string]string{} // base → exporteur
	for i := range l {
		e := &l[i]
		if e.famille == nil || !e.marche || e.etiquette == "non" || len(cibles) >= maxExporteursDocker {
			continue
		}
		base := e.etiquette
		if base == "" {
			base = seuleBase(l, e, func(b *conteneurBase) bool { return e.projet != "" && b.projet == e.projet })
		}
		if base == "" {
			base = seuleBase(l, e, func(b *conteneurBase) bool {
				return slices.ContainsFunc(b.reseaux, func(r string) bool { return slices.Contains(e.reseaux, r) })
			})
		}
		// Deux exporteurs pour une base : le second garde son propre nom.
		nom := e.nom
		if base != "" && exporteurs[base] == "" {
			nom, exporteurs[base] = base, e.nom
		}
		cibles = append(cibles, cibleBase{job: config.PrefixeJobDocker + metrics.Propre(nom, 200), famille: e.famille, adresses: adressesExporteur(l, e)})
	}
	return cibles, exporteurs
}

// seuleBase : nom de la seule base de la bonne sorte qui convient ("" : aucune
// ou plusieurs).
func seuleBase(l []conteneurBase, e *conteneurBase, convient func(*conteneurBase) bool) string {
	trouvee := ""
	for i := range l {
		b := &l[i]
		if b.moteur == "" || famillesMoteur[b.moteur] != e.famille || !convient(b) {
			continue
		}
		if trouvee != "" {
			return ""
		}
		trouvee = b.nom
	}
	return trouvee
}

// adressesExporteur : où joindre l'exporteur depuis la machine : ses adresses
// sur les réseaux Docker, puis ses ports publiés (Docker sans root, macvlan).
func adressesExporteur(l []conteneurBase, e *conteneurBase) []string {
	port := strconv.Itoa(e.famille.port)
	var out []string
	ips := e.adresses
	if e.mode == "host" {
		ips = []string{"127.0.0.1"}
	} else if id, ok := strings.CutPrefix(e.mode, "container:"); ok {
		// Réseau d'un autre conteneur : les adresses sont les siennes.
		for i := range l {
			if l[i].id == id || l[i].nom == id {
				ips = l[i].adresses
			}
		}
	}
	for _, ip := range ips {
		if ip != "" {
			out = append(out, net.JoinHostPort(ip, port))
		}
	}
	return append(out, e.publies...)
}

// ajouterBases : une série par base trouvée. exporter vide : pas suivie.
func ajouterBases(b *metrics.Batch, l []conteneurBase, exporteurs map[string]string) {
	n := 0
	for _, x := range l {
		if x.moteur == "" || n >= maxBasesDocker {
			continue
		}
		n++
		reseau := x.mode
		if x.mode != "host" && x.mode != "none" && !strings.HasPrefix(x.mode, "container:") {
			reseau = ""
			for _, r := range x.reseaux {
				// « bridge » en dernier choix : les noms n'y sont pas résolus.
				if reseau == "" || reseau == "bridge" {
					reseau = r
				}
			}
		}
		b.Add("node_docker_container_database_info", 1, metrics.L("name", x.nom), metrics.L("project", x.projet), metrics.L("engine", x.moteur),
			metrics.L("image", metrics.Propre(x.image, 200)), metrics.L("network", metrics.Propre(reseau, 200)), metrics.L("exporter", exporteurs[x.nom]))
	}
}

// BasesDocker lit les exporteurs trouvés par le relevé Docker.
type BasesDocker struct {
	journal *slog.Logger
	client  *http.Client
	reveil  chan struct{}

	mu     sync.Mutex
	cibles []cibleBase
	pret   metrics.Batch // séries lues, pas encore envoyées

	bonnes  map[string]string // job → adresse qui a répondu (Tourner seulement)
	erreurs map[string]string // job → dernière erreur écrite au journal
	perdues map[string]bool   // job → mesures perdues, déjà dit au journal
}

// NouvellesBasesDocker prépare la lecture : ni proxy, ni redirection,
// adresses de la machine ou d'un réseau privé seulement.
func NouvellesBasesDocker(journal *slog.Logger) *BasesDocker {
	d := &net.Dialer{Timeout: 3 * time.Second, Control: controleBase}
	return &BasesDocker{journal: journal, reveil: make(chan struct{}, 1), bonnes: map[string]string{}, erreurs: map[string]string{}, perdues: map[string]bool{},
		client: &http.Client{Transport: &http.Transport{Proxy: nil, DialContext: d.DialContext, DisableKeepAlives: true},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func controleBase(_, adresse string, _ syscall.RawConn) error {
	a, err := netip.ParseAddrPort(adresse)
	if err != nil {
		return err
	}
	if ip := a.Addr().Unmap(); !ip.IsLoopback() && !config.AdressePrivee(ip) {
		return errors.New("adresse hors du LAN refusée")
	}
	return nil
}

func (x *BasesDocker) Nom() string { return "bases_docker" }
func (x *BasesDocker) Lent() bool  { return false }

// Collecter envoie ce que Tourner a lu depuis le dernier relevé.
func (x *BasesDocker) Collecter(b *metrics.Batch) error {
	x.mu.Lock()
	defer x.mu.Unlock()
	b.Samples = append(b.Samples, x.pret.Samples...)
	x.pret.Reset(0)
	return nil
}

// suivre : nouvelle liste d'exporteurs, donnée par le relevé Docker.
func (x *BasesDocker) suivre(cibles []cibleBase) {
	x.mu.Lock()
	nouvelle := len(cibles) != len(x.cibles)
	x.cibles = cibles
	x.mu.Unlock()
	if nouvelle { // vue sans attendre la minute suivante
		select {
		case x.reveil <- struct{}{}:
		default:
		}
	}
}

// Tourner : une lecture par minute, jusqu'à l'arrêt.
func (x *BasesDocker) Tourner(ctx context.Context) {
	t := time.NewTicker(rythmeBases)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-x.reveil:
		}
		x.passe(ctx)
	}
}

// alleger fait de la place à l'étiquette « job » : le nom du serveur d'abord
// (le même sur toute la page). Avant, la série était jetée sans rien dire, et
// l'alerte « transaction trop longue » avec elle (SPEC § 468).
func alleger(s *metrics.Sample) bool {
	for i := range s.N {
		if n := s.Labels[i].Name; n == "server" || n == "exported_server" {
			copy(s.Labels[i:], s.Labels[i+1:s.N])
			s.N--
			return true
		}
	}
	return false
}

// passe lit chaque exporteur, l'un après l'autre.
func (x *BasesDocker) passe(ctx context.Context) {
	x.mu.Lock()
	cibles := x.cibles
	x.mu.Unlock()
	vus := map[string]bool{}
	for _, c := range cibles {
		vus[c.job] = true
		b := metrics.NewBatch(64, nil)
		err := x.lire(ctx, c, b)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			b.Reset(0) // lecture en échec : rien de la page n'est gardé
			b.Add("up", 0)
			b.Add("mirador_releve_erreur", float64(time.Now().Unix()), metrics.L("motif", prom.Motif(err)))
			if x.journal != nil && x.erreurs[c.job] != err.Error() {
				x.journal.Warn("base sous Docker : exporteur illisible", "base", c.job, "erreur", err)
			}
			x.erreurs[c.job] = err.Error()
		} else {
			b.Add("up", 1)
			delete(x.erreurs, c.job)
		}
		x.mu.Lock()
		// Pas de relevé depuis longtemps (agent bloqué) : le plus ancien part.
		if len(x.pret.Samples) > 2*maxSeriesBase*maxExporteursDocker {
			x.pret.Reset(0)
		}
		perdues := 0
		for _, s := range b.Samples {
			if s.N == metrics.MaxLabels && !alleger(&s) {
				perdues++
				continue
			}
			s.Labels[s.N] = metrics.L("job", c.job)
			s.N++
			x.pret.Samples = append(x.pret.Samples, s)
		}
		x.mu.Unlock()
		if perdues > 0 && x.journal != nil && !x.perdues[c.job] {
			x.perdues[c.job] = true // une fois par base
			x.journal.Warn("base sous Docker : mesures avec trop d'étiquettes, pas gardées", "base", c.job, "mesures", perdues)
		}
	}
	for job := range x.bonnes {
		if !vus[job] {
			delete(x.bonnes, job)
			delete(x.erreurs, job)
			delete(x.perdues, job)
		}
	}
}

// lire essaie les adresses de l'exporteur, celle qui a déjà répondu d'abord.
func (x *BasesDocker) lire(ctx context.Context, c cibleBase, b *metrics.Batch) error {
	ctx, fin := context.WithTimeout(ctx, delaiBase)
	defer fin()
	adresses := slices.Clone(c.adresses)
	if i := slices.Index(adresses, x.bonnes[c.job]); i > 0 {
		adresses[0], adresses[i] = adresses[i], adresses[0]
	}
	err := errors.New("exporteur sans adresse sur un réseau Docker")
	for _, a := range adresses {
		b.Reset(0)
		if err = x.lireUne(ctx, "http://"+a+"/metrics", c.famille, b); err == nil {
			x.bonnes[c.job] = a
			return nil
		}
	}
	return err
}

func (x *BasesDocker) lireUne(ctx context.Context, adresse string, f *familleBase, b *metrics.Batch) error {
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, adresse, nil)
	if err != nil {
		return err
	}
	r.Header.Set("User-Agent", "mirador-agent")
	resp, err := x.client.Do(r)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("exporteur %s → HTTP %d", adresse, resp.StatusCode)
	}
	bl, err := prom.Analyser(io.LimitReader(resp.Body, tailleMaxBase), b, f.garder, maxSeriesBase)
	if err == nil && bl.Series == 0 {
		return errors.New("exporteur : aucune mesure de base de données")
	}
	return err
}
