// SPDX-License-Identifier: GPL-3.0-or-later

package collect

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"mirador-stack/internal/agent/direct"
	"mirador-stack/internal/agent/metrics"
)

// Docker produit les métriques de obs-docker.py utilisées par les règles et
// dashboards (SPEC.md § 4.1) :
//
//	node_docker_up
//	node_docker_container_running{name,project,state,restart_policy}
//	node_docker_container_restart_count{name,project}
//	node_docker_container_oom_killed{name,project}
//	node_docker_container_healthy{name,project}     (absent sans healthcheck, ou arrêté)
//	node_docker_container_cpu_seconds_total{name,project}
//	node_docker_container_memory_bytes{name,project}
//	node_docker_container_memory_limit_bytes{name,project}
//	node_docker_container_network_receive_bytes_total{name,project}
//	node_docker_container_network_transmit_bytes_total{name,project}
//	  (absents en mode réseau « host » ou « none » : réseau de l'hôte)
//	node_docker_container_database_info{name,project,engine,image,network,exporter}  (SPEC § 423)
//
// et, une fois par heure, la place à récupérer (docker_place.go, SPEC § 496).
//
// Accès (SPEC.md § 6.5) : uniquement par un proxy de socket Docker en lecture
// seule (tecnativa/docker-socket-proxy, CONTAINERS=1, POST=0), jamais par
// /var/run/docker.sock directement. Seuls les champs utiles des réponses sont
// décodés : les variables d'environnement des conteneurs (secrets possibles)
// sont ignorées.
type Docker struct {
	base   string // http://127.0.0.1:2375 ou http://unix (socket)
	client *http.Client
	delai  time.Duration
	// Masquer : masquage des logs appliqué à la sortie du test de santé
	// (nil : sortie telle quelle).
	Masquer func(string) string
	// Moteur derrière le proxy (« docker » ou « podman », SPEC § 214.10),
	// relu toutes les heures par GET /version.
	moteur, versionMoteur string
	moteurLu              time.Time
	versionAPI            string      // « 1.51 » ; "" : inconnue
	place                 placeDocker // images et volumes qui ne servent plus (SPEC § 496)
	// Bases : lecture des exporteurs de bases de données (SPEC § 423 ; nil :
	// les bases sont signalées, pas lues).
	Bases *BasesDocker
	// noms : début de l'identifiant → nom, au dernier relevé (SPEC § 427).
	noms map[string]string
	// enMarche : pour le direct de la page Conteneurs (SPEC § 526), lu par
	// une autre tâche.
	enMarche atomic.Pointer[[]direct.Conteneur]
}

// EnMarche : conteneurs en marche au dernier relevé. Ne pas modifier.
func (d *Docker) EnMarche() []direct.Conteneur {
	if l := d.enMarche.Load(); l != nil {
		return *l
	}
	return nil
}

// NomConteneur : nom d'un conteneur d'après les 12 premiers caractères de
// son identifiant ("" : inconnu).
func (d *Docker) NomConteneur(id string) string { return d.noms[id] }

// lireMoteur : Docker ou Podman (API compatible), d'après GET /version
// (« Components[].Name » vaut « Podman Engine » chez Podman). Une erreur
// (proxy qui refuse /version) n'empêche rien : « docker » par défaut.
func (d *Docker) lireMoteur(ctx context.Context, maintenant time.Time) {
	if !d.moteurLu.IsZero() && maintenant.Sub(d.moteurLu) < time.Hour {
		return
	}
	d.moteurLu = maintenant
	var v struct {
		Version    string `json:"Version"`
		APIVersion string `json:"ApiVersion"`
		Components []struct {
			Name string `json:"Name"`
		} `json:"Components"`
	}
	if d.get(ctx, "/version", &v) != nil {
		if d.moteur == "" {
			d.moteur = "docker"
		}
		return
	}
	d.moteur, d.versionMoteur, d.versionAPI = "docker", texteSante(v.Version), v.APIVersion
	for _, c := range v.Components {
		if strings.Contains(strings.ToLower(c.Name), "podman") {
			d.moteur = "podman"
		}
	}
}

// NewDocker crée le collecteur. adresse : « http://127.0.0.1:2375 » ou
// « unix:///chemin/vers/socket » (déjà validée par la configuration).
func NewDocker(adresse string) (*Docker, error) {
	d := &Docker{delai: 20 * time.Second}
	base, transport, err := TransportDocker(adresse)
	if err != nil {
		return nil, err
	}
	transport.MaxIdleConns, transport.IdleConnTimeout = 2, 2*time.Minute
	d.base = base
	d.client = &http.Client{Transport: transport, Timeout: 10 * time.Second}
	return d, nil
}

// TransportDocker : adresse de base des requêtes et transport HTTP vers le
// proxy Docker (« http://127.0.0.1:2375 » ou « unix:///chemin »). Partagé
// avec l'écoute des événements (veille, SPEC § 185).
func TransportDocker(adresse string) (string, *http.Transport, error) {
	transport := &http.Transport{}
	u, err := url.Parse(adresse)
	if err != nil {
		return "", nil, err
	}
	switch u.Scheme {
	case "http":
		return strings.TrimRight(adresse, "/"), transport, nil
	case "unix":
		chemin := u.Path
		transport.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			var dialer net.Dialer
			return dialer.DialContext(ctx, "unix", chemin)
		}
		return "http://docker", transport, nil
	}
	return "", nil, fmt.Errorf("adresse Docker %q : http:// ou unix:// attendu", adresse)
}

func (d *Docker) Nom() string { return "docker" }
func (d *Docker) Lent() bool  { return true }

// Champs lus dans les réponses de l'API Docker (le reste est ignoré).
type conteneurListe struct {
	ID     string            `json:"Id"`
	Names  []string          `json:"Names"`
	State  string            `json:"State"`
	Image  string            `json:"Image"`
	ImgID  string            `json:"ImageID"`
	Labels map[string]string `json:"Labels"`
	// Ports publiés (SPEC § 123) : seuls ceux qui ont un port public.
	Ports []struct {
		IP          string `json:"IP"`
		PrivatePort int    `json:"PrivatePort"`
		PublicPort  int    `json:"PublicPort"`
		Type        string `json:"Type"`
	} `json:"Ports"`
}

type conteneurDetail struct {
	RestartCount int `json:"RestartCount"`
	// Image demandée (SPEC § 423). Les variables d'environnement, juste à
	// côté dans la réponse, ne sont pas lues.
	Config struct {
		Image string `json:"Image"`
	} `json:"Config"`
	NetworkSettings struct {
		Networks map[string]struct {
			IPAddress         string `json:"IPAddress"`
			GlobalIPv6Address string `json:"GlobalIPv6Address"`
		} `json:"Networks"`
	} `json:"NetworkSettings"`
	HostConfig struct {
		RestartPolicy struct {
			Name string `json:"Name"`
		} `json:"RestartPolicy"`
		// Mode réseau : « bridge », « host », « none », « container:… » ou
		// le nom d'un réseau. Lu dans la même réponse, sans requête de plus.
		NetworkMode string `json:"NetworkMode"`
		// Droits du conteneur sur la machine (SPEC § 351).
		Privileged bool     `json:"Privileged"`
		CapAdd     []string `json:"CapAdd"`
	} `json:"HostConfig"`
	Mounts []struct {
		Source string `json:"Source"`
		RW     bool   `json:"RW"`
	} `json:"Mounts"`
	State struct {
		Pid        int    `json:"Pid"` // premier processus, vu de la machine
		OOMKilled  bool   `json:"OOMKilled"`
		StartedAt  string `json:"StartedAt"`  // RFC 3339 ; « 0001-01-01… » si jamais démarré
		FinishedAt string `json:"FinishedAt"` // RFC 3339 : dernière fin
		ExitCode   int    `json:"ExitCode"`
		Health     *struct {
			Status        string `json:"Status"`
			FailingStreak int    `json:"FailingStreak"`
			// Derniers essais du test de santé (le dernier en fin de liste).
			Log []struct {
				ExitCode int    `json:"ExitCode"`
				Output   string `json:"Output"`
			} `json:"Log"`
		} `json:"Health"`
	} `json:"State"`
}

type conteneurStats struct {
	CPUStats struct {
		CPUUsage struct {
			TotalUsage uint64 `json:"total_usage"` // nanosecondes
		} `json:"cpu_usage"`
	} `json:"cpu_stats"`
	MemoryStats struct {
		Usage uint64            `json:"usage"`
		Limit uint64            `json:"limit"`
		Stats map[string]uint64 `json:"stats"`
	} `json:"memory_stats"`
	// Trafic par interface du conteneur (« eth0 »…). Absent ou vide en mode
	// réseau « host » ou « none ».
	Networks map[string]struct {
		RxBytes uint64 `json:"rx_bytes"`
		TxBytes uint64 `json:"tx_bytes"`
	} `json:"networks"`
}

func (d *Docker) Collecter(b *metrics.Batch) error {
	ctx, annuler := context.WithTimeout(context.Background(), d.delai)
	defer annuler()

	var liste []conteneurListe
	if err := d.get(ctx, "/containers/json?all=1", &liste); err != nil {
		b.Add("node_docker_up", 0)
		return err
	}
	b.Add("node_docker_up", 1)
	d.lireMoteur(ctx, time.Now())
	b.Add("mirador_conteneurs_moteur_info", 1, metrics.L("moteur", d.moteur), metrics.L("version", d.versionMoteur))

	var premiereErreur error
	var bases []conteneurBase
	var enMarche []direct.Conteneur
	noms := make(map[string]string, len(liste))
	d.noms = noms
	for _, c := range liste {
		nom := c.ID
		if len(nom) > 12 {
			nom = nom[:12]
		}
		if len(c.Names) > 0 {
			nom = strings.TrimPrefix(c.Names[0], "/")
		}
		noms[c.ID[:min(12, len(c.ID))]] = nom
		base := [2]metrics.Label{
			metrics.L("name", nom),
			metrics.L("project", c.Labels["com.docker.compose.project"]),
		}

		var det conteneurDetail
		if err := d.get(ctx, "/containers/"+url.PathEscape(c.ID)+"/json", &det); err != nil {
			premiereErreur = garderPremiere(premiereErreur, err)
			continue
		}
		bases = noterBase(bases, nom, c, det)
		politique := det.HostConfig.RestartPolicy.Name
		if politique == "" {
			politique = "no"
		}
		b.Add("node_docker_container_running", bool01(c.State == "running"),
			base[0], base[1], metrics.L("state", c.State), metrics.L("restart_policy", politique))
		b.Add("node_docker_container_restart_count", float64(det.RestartCount), base[:]...)
		// Image du conteneur (suivi des changements, SPEC § 47 : « recréé :
		// image A → B »). Coupée à 200 caractères.
		if img := c.Image; img != "" {
			if len(img) > 200 {
				img = img[:200]
			}
			b.Add("node_docker_container_info", 1, base[0], base[1], metrics.L("image", img), metrics.L("image_id", idImage(c.ImgID)))
		}
		// Service Compose et ses dépendances (« depends_on »), pour réunir
		// les conteneurs en boucle d'une même panne (SPEC § 220). Une série
		// par conteneur Compose ; « ! » : label illisible (le serveur garde
		// alors une alerte par conteneur).
		if svc := c.Labels["com.docker.compose.service"]; svc != "" && nomCompose(svc) {
			deps := dependancesCompose(c.Labels["com.docker.compose.depends_on"])
			b.Add("node_docker_container_compose_info", 1, base[0], base[1], metrics.L("service", svc),
				metrics.L("depends_on", deps))
		}
		b.Add("node_docker_container_oom_killed", bool01(det.State.OOMKilled), base[:]...)
		// Santé d'un conteneur en marche seulement (revue du 25/12) : à
		// l'arrêt, Docker laisse « unhealthy », et un conteneur arrêté exprès
		// alertait. S'il ne devait pas s'arrêter, ConteneurArrete le dit.
		if h := det.State.Health; c.State == "running" && h != nil && (h.Status == "healthy" || h.Status == "unhealthy") {
			b.Add("node_docker_container_healthy", bool01(h.Status == "healthy"), base[:]...)
			// Non sain : pourquoi (SPEC § 123). Sortie du dernier essai,
			// première ligne, 200 caractères, masquée comme les logs ; envoyée
			// seulement tant que le conteneur est non sain (une série).
			if h.Status == "unhealthy" && len(h.Log) > 0 {
				dernier := h.Log[len(h.Log)-1]
				sortie := texteSante(dernier.Output)
				if d.Masquer != nil {
					sortie = d.Masquer(sortie)
				}
				b.Add("node_docker_container_health_failing_streak", float64(h.FailingStreak), base[:]...)
				b.Add("node_docker_container_health_info", 1, base[0], base[1], metrics.L("sortie", sortie),
					metrics.L("code", strconv.Itoa(dernier.ExitCode)))
			}
		}
		// Ports publiés (SPEC § 123) : « 443 → 8443/tcp » sur la fiche. 20
		// au plus par conteneur ; doublons IPv4/IPv6 réunis.
		vusPorts := map[string]bool{}
		for _, p := range c.Ports {
			if p.PublicPort <= 0 || len(vusPorts) >= maxPortsConteneur {
				continue
			}
			cle := strconv.Itoa(p.PublicPort) + "/" + strconv.Itoa(p.PrivatePort) + "/" + p.Type
			if vusPorts[cle] {
				continue
			}
			vusPorts[cle] = true
			b.Add("node_docker_container_port", 1, base[0], base[1], metrics.L("public", strconv.Itoa(p.PublicPort)),
				metrics.L("prive", strconv.Itoa(p.PrivatePort)), metrics.L("proto", p.Type))
		}
		if c.State != "running" {
			// Code de sortie d'un conteneur arrêté (SPEC § 123) : « code 137 »
			// (tué, souvent la mémoire), « code 1 » (erreur de l'application).
			b.Add("node_docker_container_exit_code", float64(det.State.ExitCode), base[:]...)
			// Conteneur ponctuel (sauvegarde, tâche) : il tourne puis
			// s'arrête, sans redémarrage automatique. Sa dernière exécution
			// est une tâche planifiée (SPEC § 80).
			if c.State == "exited" && (politique == "no" || politique == "on-failure") {
				debut, e1 := time.Parse(time.RFC3339Nano, det.State.StartedAt)
				fin, e2 := time.Parse(time.RFC3339Nano, det.State.FinishedAt)
				if e1 == nil && e2 == nil && debut.Year() > 2000 && fin.Year() > 2000 {
					AjouterTache(b, "docker", nom, debut, fin, det.State.ExitCode, time.Time{})
				}
			}
			continue
		}
		enMarche = append(enMarche, direct.Conteneur{ID: c.ID, Nom: nom, PID: det.State.Pid})
		// Démarré depuis (colonne « Depuis » de la page Conteneurs, SPEC § 42).
		// Texte lu à part : une date illisible ne fait jamais perdre le conteneur.
		if debut, err := time.Parse(time.RFC3339Nano, det.State.StartedAt); err == nil && debut.Year() > 2000 {
			b.Add("node_docker_container_started_timestamp_seconds", float64(debut.Unix()), base[:]...)
		}

		for _, r := range risquesConteneur(c, det) {
			b.Add("node_docker_container_risk", 1, base[0], base[1], metrics.L("risk", r[0]), metrics.L("detail", r[1]))
		}

		// « one-shot » : réponse immédiate, sans attendre un second échantillon.
		var st conteneurStats
		if err := d.get(ctx, "/containers/"+url.PathEscape(c.ID)+"/stats?stream=false&one-shot=true", &st); err != nil {
			premiereErreur = garderPremiere(premiereErreur, err)
			continue
		}
		b.Add("node_docker_container_cpu_seconds_total", float64(st.CPUStats.CPUUsage.TotalUsage)/1e9, base[:]...)
		if st.MemoryStats.Usage > 0 {
			// Même calcul que « docker stats » : usage moins le cache inactif
			// (inactive_file en cgroup v2, total_inactive_file en cgroup v1).
			cache, ok := st.MemoryStats.Stats["inactive_file"]
			if !ok {
				cache = st.MemoryStats.Stats["total_inactive_file"]
			}
			utilise := st.MemoryStats.Usage
			if cache < utilise {
				utilise -= cache
			} else {
				utilise = 0
			}
			b.Add("node_docker_container_memory_bytes", float64(utilise), base[:]...)
		}
		if st.MemoryStats.Limit > 0 {
			b.Add("node_docker_container_memory_limit_bytes", float64(st.MemoryStats.Limit), base[:]...)
		}
		// Trafic réseau (maquette du 30/11) : somme de toutes les interfaces
		// du conteneur, sans étiquette d'interface. Mode « host » ou « none »
		// (ou « networks » absent) : rien, le serveur affiche « réseau de
		// l'hôte ». Mode « container:<autre> » : il partage le réseau d'un
		// autre conteneur, déjà compté chez lui (sinon compté deux fois).
		// Compteurs cumulés depuis le démarrage du conteneur : ils repartent
		// de zéro au redémarrage, rate() le gère.
		mode := det.HostConfig.NetworkMode
		if len(st.Networks) > 0 && mode != "host" && mode != "none" && !strings.HasPrefix(mode, "container:") {
			var recu, emis uint64
			for _, n := range st.Networks {
				recu += n.RxBytes
				emis += n.TxBytes
			}
			b.Add("node_docker_container_network_receive_bytes_total", float64(recu), base[:]...)
			b.Add("node_docker_container_network_transmit_bytes_total", float64(emis), base[:]...)
		}
	}
	d.enMarche.Store(&enMarche)
	cibles, exporteurs := relierBases(bases)
	ajouterBases(b, bases, exporteurs)
	if d.Bases != nil {
		d.Bases.suivre(cibles)
	}
	d.ajouterPlace(b, liste, time.Now())
	return premiereErreur
}

// tailleMaxReponse borne une réponse de l'API (protection mémoire).
const tailleMaxReponse = 4 << 20

// errDockerRefuse : le relais ne laisse pas passer ce chemin.
var errDockerRefuse = errors.New("accès refusé")

// get fait une requête GET et décode la réponse JSON dans v.
func (d *Docker) get(ctx context.Context, chemin string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.base+chemin, nil)
	if err != nil {
		return err
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		if resp.StatusCode == http.StatusForbidden {
			return fmt.Errorf("proxy Docker : %w (CONTAINERS=1 attendu)", errDockerRefuse)
		}
		return fmt.Errorf("API Docker %s : HTTP %d", chemin, resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, tailleMaxReponse)).Decode(v)
}

// garderPremiere garde la première erreur rencontrée.
func garderPremiere(premiere, nouvelle error) error {
	if premiere != nil {
		return premiere
	}
	return nouvelle
}

// maxPortsConteneur : ports publiés envoyés au plus par conteneur.
const maxPortsConteneur = 20

// texteSante : première ligne non vide de la sortie du test de santé,
// sans caractères de contrôle, 200 caractères au plus (étiquette).
func texteSante(s string) string {
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimSpace(strings.Map(func(r rune) rune {
			if r < 0x20 || r == 0x7f {
				return ' '
			}
			return r
		}, l))
		if l != "" {
			if r := []rune(l); len(r) > 200 {
				l = string(r[:200]) + "…"
			}
			return l
		}
	}
	return "(sortie vide)"
}

// idImage : empreinte de l'image qui tourne (« sha256:… »), comparée par le
// serveur à celle publiée (SPEC § 400). Podman l'écrit sans « sha256: ».
func idImage(s string) string {
	h := strings.TrimPrefix(s, "sha256:")
	if len(h) != 64 || strings.Trim(h, "0123456789abcdef") != "" {
		return ""
	}
	return "sha256:" + h
}

// Bornes du label « depends_on » de Compose.
const (
	maxDependancesCompose = 20
	maxNomCompose         = 64
)

// nomCompose : nom de service Compose accepté (lettres, chiffres, « . _ - »).
func nomCompose(s string) bool {
	if s == "" || len(s) > maxNomCompose {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

// dependancesCompose : services dont dépend le conteneur, d'après le label
// « com.docker.compose.depends_on » (« crowdsec:service_started:false,
// redis:service_healthy:true »), triés et séparés par des virgules. Vide :
// aucune dépendance (ou Compose trop ancien pour poser ce label). « ! » :
// label illisible (nom invalide, trop de dépendances) : le serveur ne
// devine rien et garde une alerte par conteneur.
func dependancesCompose(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	parties := strings.Split(v, ",")
	if len(parties) > maxDependancesCompose {
		return "!"
	}
	vus := map[string]bool{}
	noms := make([]string, 0, len(parties))
	for _, p := range parties {
		nom, _, _ := strings.Cut(strings.TrimSpace(p), ":")
		if !nomCompose(nom) {
			return "!"
		}
		if !vus[nom] {
			vus[nom] = true
			noms = append(noms, nom)
		}
	}
	slices.Sort(noms)
	return strings.Join(noms, ",")
}
