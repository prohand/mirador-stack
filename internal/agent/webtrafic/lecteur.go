// SPDX-License-Identifier: GPL-3.0-or-later

package webtrafic

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"mirador-stack/internal/agent/dockerlogs"
	"mirador-stack/internal/agent/journal"
	"mirador-stack/internal/agent/metrics"
	"mirador-stack/internal/gardien"
	"mirador-stack/internal/protocole"
)

// Lecteur : trouve les journaux d'accès de la machine, les lit et compte
// (SPEC § 219.2). Il ne lance aucune commande et n'ouvre aucun port :
//   - fichiers sur l'hôte (/var/log/nginx…, chemins des fichiers de
//     configuration de nginx et Apache), suivis chaque seconde ;
//   - sortie des conteneurs de serveurs web, par le proxy Docker en lecture
//     seule déjà utilisé ; fichiers écrits dans leurs volumes (NPM…) ;
//   - journal du système (HAProxy, nginx en syslog), lu par la chaîne des
//     logs de l'agent quand elle est active.
//
// C'est aussi un collecteur : à chaque relevé, il ajoute les compteurs et
// l'état des sources.
type Lecteur struct {
	opt     Options
	cpt     *Compteurs
	ignorer map[string]bool

	mu       sync.Mutex
	sources  map[string]*source
	fichiers map[string]*suiviFichier // id de source → suivi
	// vusDocker : nom de conteneur suivi → dernier passage du suiveur
	// Docker (Garder). Sert à oublier les conteneurs disparus (voir
	// oublierConteneurs).
	vusDocker map[string]time.Time
	docker    *dockerlogs.Suiveur

	direct captureDirect // trafic web en direct (lot 2), seulement page ouverte
	cls    *Classements  // classements horaires et 4xx par adresse (lot 3)
	err    erreurs5xx    // 5xx gardées 24 h par le serveur (SPEC § 219.17)
	att    attaques      // requêtes d'attaque (SPEC § 355)

	// Lot 4 : formats personnalisés compilés (par source), refusés, et
	// pages de métriques de repli (état protégé par mu).
	modeles map[string]*Modele
	refuses map[string]bool
	replis  []*etatRepli
}

// Options du lecteur.
type Options struct {
	// Ignorer : sources à ne pas lire (identifiants, case « Suivi » de
	// l'interface).
	Ignorer []string
	// Docker : adresse du proxy Docker en lecture seule ("" : pas de Docker).
	Docker string
	// Racine : "/" en service ; un dossier de test sinon.
	Racine  string
	Journal *slog.Logger
	// SansDetail : ni chemins, ni adresses, ni défilé dans le direct
	// (réglage « Chemins, adresses et défilé », SPEC § 219.8).
	SansDetail bool
	// Adresses : AdressesEntieres, AdressesMasquees ou AdressesAucune
	// (SPEC § 219.10), appliqué ici, avant tout envoi.
	Adresses string
	// Masquer : masquage des logs appliqué aux chemins (nil : aucun).
	Masquer func(string) string
	// Formats : format personnalisé par source (identifiant → log_format
	// de nginx ou LogFormat d'Apache), essayé avant les autres (SPEC
	// § 219.14).
	Formats map[string]string
	// Repli : pages de métriques lues si aucun journal du serveur n'est lu.
	Repli []Repli
}

// Bornes.
const (
	maxSources       = 60
	periodeRecherche = 30 * time.Second
	periodeLecture   = time.Second
	// oubliDocker : un conteneur absent de la liste Docker et que le
	// suiveur n'a plus vu depuis ce délai est oublié (deux passes du
	// suiveur : un conteneur qui vient d'apparaître n'est pas retiré).
	oubliDocker = 2 * periodeRecherche
)

// Genres de source (début de l'identifiant).
const (
	genreFichier = "fichier"
	genreDocker  = "docker"
	genreJournal = "journal"
)

// source : un journal d'accès lu.
type source struct {
	id, serveur, genre string

	mu                    sync.Mutex
	an                    Analyseur
	reconnues, illisibles uint64
	avecDuree, avecHote   bool
	etat                  string // "", "droits" (fichier illisible pour l'agent), "format" (modèle refusé)
}

// Nouveau : lecteur prêt (rien ne tourne avant Tourner).
func Nouveau(opt Options) *Lecteur {
	if opt.Racine == "" {
		opt.Racine = "/"
	}
	if opt.Journal == nil {
		opt.Journal = slog.New(slog.DiscardHandler)
	}
	l := &Lecteur{opt: opt, cpt: NouveauxCompteurs(), cls: NouveauxClassements(), ignorer: map[string]bool{},
		sources: map[string]*source{}, fichiers: map[string]*suiviFichier{}, vusDocker: map[string]time.Time{}}
	for _, id := range opt.Ignorer {
		l.ignorer[id] = true
	}
	// Formats personnalisés : compilés une fois ; un modèle refusé est
	// signalé par l'état « format » de la source (et dans le journal).
	l.modeles = map[string]*Modele{}
	l.refuses = map[string]bool{}
	for id, f := range opt.Formats {
		m, err := CompilerModele(f)
		if err != nil {
			opt.Journal.Warn("trafic web : format personnalisé refusé", "source", id, "erreur", err)
			l.refuses[id] = true
			continue
		}
		l.modeles[id] = m
	}
	l.replis = preparerReplis(opt.Repli, opt.Journal)
	return l
}

// Nom, Lent : collecteur (rythme normal).
func (l *Lecteur) Nom() string { return "trafic_web" }
func (l *Lecteur) Lent() bool  { return false }

// Tourner : recherche des sources toutes les 30 s, lecture des fichiers
// chaque seconde, sortie des conteneurs en continu ; jusqu'à l'arrêt.
func (l *Lecteur) Tourner(ctx context.Context) {
	if l.opt.Docker != "" {
		s, err := dockerlogs.NewSuiveur(l.opt.Docker, l.ligneDocker, l.opt.Journal)
		if err != nil {
			l.opt.Journal.Warn("trafic web : proxy Docker inutilisable", "erreur", err)
		} else {
			s.Garder = l.garderConteneur
			l.docker = s
			go gardien.Lancer(ctx, "trafic web", s.Tourner)
		}
	}
	if len(l.replis) > 0 {
		go gardien.Lancer(ctx, "trafic web", l.tournerReplis)
	}
	l.rechercher(ctx)
	recherche := time.NewTicker(periodeRecherche)
	defer recherche.Stop()
	lecture := time.NewTicker(periodeLecture)
	defer lecture.Stop()
	for {
		select {
		case <-ctx.Done():
			l.fermer()
			return
		case <-recherche.C:
			l.rechercher(ctx)
		case <-lecture.C:
			l.lireFichiers()
		}
	}
}

// rechercher : fichiers de l'hôte et des volumes des conteneurs.
func (l *Lecteur) rechercher(ctx context.Context) {
	trouves := fichiersHote(l.opt.Racine)
	// enMarche : noms des conteneurs en marche (nil : liste inconnue, rien
	// n'est oublié).
	var enMarche map[string]bool
	if l.docker != nil {
		ctxL, annuler := context.WithTimeout(ctx, 10*time.Second)
		cs, err := l.docker.Lister(ctxL)
		annuler()
		if err == nil {
			enMarche = make(map[string]bool, len(cs))
			for _, c := range cs {
				enMarche[c.Nom] = true
				for chemin, sv := range fichiersConteneur(l.opt.Racine, c) {
					if _, deja := trouves[chemin]; !deja {
						trouves[chemin] = sv
					}
				}
			}
		}
	}
	chemins := make([]string, 0, len(trouves))
	for c := range trouves {
		chemins = append(chemins, c)
	}
	sort.Strings(chemins)
	l.mu.Lock()
	defer l.mu.Unlock()
	vus := map[string]bool{}
	for _, chemin := range chemins {
		vus[genreFichier+":"+chemin] = true
	}
	// Fichiers disparus (supprimés, conteneur arrêté) : plus suivis. En
	// premier : leur place sert aux nouveaux.
	for id, f := range l.fichiers {
		if !vus[id] {
			f.fermer()
			delete(l.fichiers, id)
			delete(l.sources, id)
		}
	}
	for _, chemin := range chemins {
		id := genreFichier + ":" + chemin
		if _, suivi := l.fichiers[id]; suivi || l.ignorer[id] {
			continue
		}
		src := l.sourceVerrou(id, trouves[chemin], genreFichier)
		if src == nil {
			break // trop de sources ; les fichiers déjà suivis le restent
		}
		l.fichiers[id] = &suiviFichier{chemin: chemin, src: src}
	}
	if enMarche != nil {
		l.oublierConteneurs(enMarche, time.Now())
	}
}

// oublierConteneurs : retire les sources « docker:<nom> » des conteneurs
// qui ne tournent plus (absents de enMarche et plus vus par le suiveur
// depuis oubliDocker). Verrou pris.
//
// Revue du 17/12 : avant, une source par nom de conteneur restait pour
// toujours. Des conteneurs renommés à chaque déploiement remplissaient les
// 60 places (maxSources) : plus aucune source nouvelle n'était lue, et la
// liste des noms grossissait sans fin.
func (l *Lecteur) oublierConteneurs(enMarche map[string]bool, maintenant time.Time) {
	for nom, vu := range l.vusDocker {
		if enMarche[nom] || maintenant.Sub(vu) < oubliDocker {
			continue
		}
		delete(l.vusDocker, nom)
		delete(l.sources, genreDocker+":"+nom)
	}
}

// lireFichiers : nouvelles lignes de chaque fichier suivi.
func (l *Lecteur) lireFichiers() {
	l.mu.Lock()
	liste := make([]*suiviFichier, 0, len(l.fichiers))
	for _, f := range l.fichiers {
		liste = append(liste, f)
	}
	l.mu.Unlock()
	for _, f := range liste {
		err := f.lire(func(ligne string) { l.traiter(f.src, ligne, true) })
		f.src.mu.Lock()
		if errors.Is(err, fs.ErrPermission) {
			f.src.etat = "droits"
		} else if err == nil && f.src.etat == "droits" {
			f.src.etat = ""
		}
		f.src.mu.Unlock()
	}
}

func (l *Lecteur) fermer() {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, f := range l.fichiers {
		f.fermer()
	}
}

// sourceVerrou : la source (créée au besoin) ; nil au-delà de maxSources.
// Appelée verrou pris.
func (l *Lecteur) sourceVerrou(id, serveur, genre string) *source {
	if s := l.sources[id]; s != nil {
		return s
	}
	if len(l.sources) >= maxSources {
		return nil
	}
	s := &source{id: id, serveur: serveur, genre: genre, an: Analyseur{Serveur: serveur, Modele: l.modeles[id]}}
	if l.refuses[id] {
		s.etat = "format"
	}
	l.sources[id] = s
	return s
}

// lire : la requête écrite dans une ligne, et le serveur de la source. Le
// verrou est rendu même si l'analyse échoue sur une erreur imprévue.
func (s *source) lire(ligne string, fichierAcces bool) (r Requete, serveur string, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r, ok = s.an.Analyser(ligne); !ok {
		if fichierAcces && strings.TrimSpace(ligne) != "" {
			s.illisibles++
		}
		return r, "", false
	}
	s.reconnues++
	if r.Duree >= 0 {
		s.avecDuree = true
	}
	if r.Hote != "" || r.Routeur != "" {
		s.avecHote = true
	}
	return r, s.serveur, true
}

// traiter : une ligne d'une source. fichierAcces : la source n'écrit que
// des accès (une ligne non reconnue compte comme illisible) ; sinon
// (sortie d'un conteneur, journal du système) les autres lignes sont des
// messages du programme, ignorés.
func (l *Lecteur) traiter(s *source, ligne string, fichierAcces bool) {
	defer gardien.Rattraper("trafic web") // une ligne mal lue est perdue seule (SPEC § 557)
	r, serveur, ok := s.lire(ligne, fichierAcces)
	if !ok {
		return
	}
	site := l.cpt.Ajouter(&r, serveur)
	if !l.opt.SansDetail { // classements horaires (lot 3) : coupés avec le détail
		l.cls.Ajouter(&r, site, serveur, &l.opt)
	}
	if !r.TCP && r.Code >= 400 && r.Code < 500 {
		l.cls.Noter4xx(r.IP) // alerte TraficWebScan (adresse en mémoire seulement)
	}
	if l.direct.actif.Load() { // une page Trafic web regarde (lot 2)
		l.direct.ajouter(&r, serveur, &l.opt, time.Now())
	}
	if !r.TCP && l.att.actif.Load() {
		l.att.noter(&r, &l.opt)
	}
	if !r.TCP && r.Code >= 500 && r.Code <= 599 && l.err.actif.Load() {
		l.err.ajouter(&r, &l.opt, time.Now())
	}
}

// --- Docker ----------------------------------------------------------------------------

// serveurImage : type de serveur web d'après l'image du conteneur ("" :
// pas un serveur web).
func serveurImage(image string) string {
	i := strings.ToLower(image)
	if j := strings.LastIndexByte(i, '@'); j >= 0 {
		i = i[:j] // empreinte
	}
	if j := strings.LastIndexByte(i, ':'); j > strings.LastIndexByte(i, '/') {
		i = i[:j] // version
	}
	nom := i[strings.LastIndexByte(i, '/')+1:]
	switch {
	case strings.Contains(i, "nginx-proxy-manager"):
		return "npm"
	case strings.Contains(nom, "traefik"):
		return "traefik"
	case strings.Contains(nom, "caddy"):
		return "caddy"
	case strings.Contains(nom, "haproxy"):
		return "haproxy"
	case nom == "httpd" || strings.Contains(nom, "apache"):
		return "apache"
	case strings.Contains(nom, "nginx") || strings.Contains(nom, "openresty") || nom == "swag":
		return "nginx"
	}
	return ""
}

// garderConteneur : le suiveur Docker ne lit que les serveurs web non
// ignorés. NPM n'écrit ses accès que dans des fichiers (lus à part).
func (l *Lecteur) garderConteneur(image, nom string) bool {
	sv := serveurImage(image)
	if sv == "" || sv == "npm" {
		return false
	}
	id := genreDocker + ":" + nom
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.ignorer[id] {
		return false
	}
	if l.sourceVerrou(id, sv, genreDocker) == nil {
		return false
	}
	l.vusDocker[nom] = time.Now()
	return true
}

// ligneDocker : une ligne de la sortie d'un conteneur suivi.
func (l *Lecteur) ligneDocker(_ time.Time, msg, conteneur, _ string) {
	l.mu.Lock()
	s := l.sources[genreDocker+":"+conteneur]
	l.mu.Unlock()
	if s != nil {
		l.traiter(s, msg, false)
	}
}

// --- Journal du système --------------------------------------------------------------------

// serveurIdent : programmes dont le journal du système peut porter des
// accès (HAProxy, nginx en « access_log syslog: », Caddy et Traefik lancés
// par systemd).
var serveurIdent = map[string]string{"haproxy": "haproxy", "nginx": "nginx", "apache2": "apache", "httpd": "apache",
	"caddy": "caddy", "traefik": "traefik"}

// Journal : une entrée du journal du système (appelée par la chaîne des
// logs de l'agent, pour chaque entrée lue).
func (l *Lecteur) Journal(e *journal.Entree) {
	ident := strings.ToLower(e.Ident)
	sv, ok := serveurIdent[ident]
	if !ok {
		return
	}
	// Au démarrage, le journal reprend à son curseur : les anciennes
	// entrées ne sont pas comptées dans la minute en cours (SPEC § 219.8,
	// reprise à la fin des journaux).
	if !e.Temps.IsZero() && time.Since(e.Temps) > 2*time.Minute {
		return
	}
	id := genreJournal + ":" + ident
	l.mu.Lock()
	if l.ignorer[id] {
		l.mu.Unlock()
		return
	}
	s := l.sourceVerrou(id, sv, genreJournal)
	l.mu.Unlock()
	if s != nil {
		l.traiter(s, e.Message, false)
	}
}

// --- Relevé ---------------------------------------------------------------------------------

// Collecter : compteurs des sites, puis état des sources :
// mirador_web_source_info{source, serveur, format, etat, duree, hote} et
// mirador_web_source_lignes_total{source, resultat}.
func (l *Lecteur) Collecter(b *metrics.Batch) error {
	l.cpt.Collecter(b)
	l.cls.CollecterScan(b, l.opt.Adresses)
	l.collecterReplis(b)
	l.mu.Lock()
	srcs := make([]*source, 0, len(l.sources))
	for _, s := range l.sources {
		srcs = append(srcs, s)
	}
	l.mu.Unlock()
	slices.SortFunc(srcs, func(a, b *source) int { return strings.Compare(a.id, b.id) })
	for _, s := range srcs {
		s.mu.Lock()
		etat := s.etat
		switch {
		case etat != "":
		case s.reconnues > 0 && s.genre == genreFichier && s.illisibles*10 > s.reconnues+s.illisibles:
			etat = "illisible" // plus de 10 % des lignes non reconnues
		case s.reconnues > 0:
			etat = "lu"
		case s.genre == genreFichier && s.illisibles >= 20:
			etat = "illisible"
		default:
			etat = "attente"
		}
		oui := func(v bool) string {
			if v {
				return "1"
			}
			return "0"
		}
		id := metrics.Propre(s.id, 300)
		b.Add("mirador_web_source_info", 1, metrics.L("source", id), metrics.L("serveur", s.serveur),
			metrics.L("format", s.an.Format), metrics.L("etat", etat), metrics.L("duree", oui(s.avecDuree)), metrics.L("hote", oui(s.avecHote)))
		b.Add("mirador_web_source_lignes_total", float64(s.reconnues), metrics.L("source", id), metrics.L("resultat", "reconnues"))
		b.Add("mirador_web_source_lignes_total", float64(s.illisibles), metrics.L("source", id), metrics.L("resultat", "illisibles"))
		s.mu.Unlock()
	}
	return nil
}

// HeuresFinies : classements des heures finies à envoyer au serveur (rien
// si le détail est coupé).
func (l *Lecteur) HeuresFinies() []protocole.TraficWebHeure {
	if l.opt.SansDetail {
		return nil
	}
	return l.cls.Finies(l.opt.Adresses == AdressesAucune)
}

// HeuresRecues : ces heures (rendues par HeuresFinies) sont arrivées (ou
// refusées) : oubliées (retrait par identité, revue du 16/12).
func (l *Lecteur) HeuresRecues(h []protocole.TraficWebHeure) { l.cls.Recues(h) }

// Compteurs : compteurs des sites (tests, mesures).
func (l *Lecteur) Compteurs() *Compteurs { return l.cpt }
