// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"cmp"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"

	"mirador-stack/internal/server/alertes"
)

// Page « Place à récupérer » (SPEC § 496) : images et volumes Docker sans
// conteneur, et cache de construction, par machine. L'agent les lit une fois
// par heure ; mirador n'efface rien, il donne les commandes à copier.

const (
	cheminPlaceDocker = "/containers/space"
	fenetrePlace      = "[130m]" // deux relevés : un raté ne vide pas la page
)

// Noms venus des machines : dans une commande seulement s'ils sont simples.
var (
	reImageDocker  = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._/:@-]{0,199}$`)
	reVolumeDocker = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,199}$`)
)

type imageInutile struct {
	Nom, Cree string // Nom vide : image sans nom, reste d'une mise à jour
	ID        string // 12 premiers caractères
	Octets    float64
}

type volumeInutile struct {
	Nom, Projet, Cree string
	Anonyme           bool // nom tiré au hasard par Docker
}

type placeMachine struct {
	Machine, Outil           string // docker ou podman
	Images, ImagesInutiles   int
	ImagesOctets, Cache      float64
	Octets                   float64 // images qui ne servent plus et cache
	VolumesInutiles          int
	Refuse                   bool // volumes refusés par le relais
	Libres                   []imageInutile
	SansNom                  int
	Volumes                  []volumeInutile
	CmdImages, CmdVoir, CmdV string
}

func (p placeMachine) ImagesPlus() int  { return p.ImagesInutiles - len(p.Libres) }
func (p placeMachine) VolumesPlus() int { return p.VolumesInutiles - len(p.Volumes) }

type vuePlaceDocker struct {
	Machines  []placeMachine // avec quelque chose à récupérer
	Propres   []string       // rien à récupérer
	Refusees  []string       // relais de l'agent trop ancien
	Attente   []string       // agent trop ancien, ou premier relevé pas encore reçu
	Octets    float64
	Images    int
	Volumes   int
	Ingestion string // adresse du serveur pour les agents
	Incomplet bool
}

func (c *Console) pagePlaceDocker(q *req) {
	ctx, lectures := suivreLectures(q.r.Context())
	v := vuePlaceDocker{Ingestion: lireInterface(ctx, c.db).Ingestion}
	par := map[string]*placeMachine{}
	lire := func(expr string, f func(m string, e alertes.Echantillon)) {
		es, err := c.instantParc(ctx, expr, q.t)
		c.lectureRatee(ctx, "place Docker", err)
		for _, e := range es {
			if m := e.Etiquettes.Get("instance"); m != "" {
				f(m, e)
			}
		}
	}
	lire(`max by (instance, genre) (last_over_time(mirador_docker_place`+fenetrePlace+`))`, func(m string, e alertes.Echantillon) {
		p := par[m]
		if p == nil {
			p = &placeMachine{Machine: m, Outil: "docker"}
			par[m] = p
		}
		switch n := int(e.Valeur); e.Etiquettes.Get("genre") {
		case "images":
			p.Images = n
		case "images_octets":
			p.ImagesOctets = e.Valeur
		case "images_inutiles":
			p.ImagesInutiles = n
		case "images_inutiles_octets":
			p.Octets += e.Valeur
		case "cache_octets":
			p.Cache = e.Valeur
			p.Octets += e.Valeur
		case "volumes_inutiles":
			p.VolumesInutiles = n
		}
	})
	lire(`max by (instance, id, image, cree) (last_over_time(mirador_docker_image_inutile_octets`+fenetrePlace+`)) > 0`, func(m string, e alertes.Echantillon) {
		if p := par[m]; p != nil {
			id := strings.TrimPrefix(e.Etiquettes.Get("id"), "sha256:")
			p.Libres = append(p.Libres, imageInutile{e.Etiquettes.Get("image"), e.Etiquettes.Get("cree"), id[:min(len(id), 12)], e.Valeur})
		}
	})
	lire(`max by (instance, volume, projet, cree) (last_over_time(mirador_docker_volume_inutile`+fenetrePlace+`)) > 0`, func(m string, e alertes.Echantillon) {
		if p := par[m]; p != nil {
			nom := e.Etiquettes.Get("volume")
			p.Volumes = append(p.Volumes, volumeInutile{nom, e.Etiquettes.Get("projet"), e.Etiquettes.Get("cree"), len(nom) == 64 && strings.Trim(nom, "0123456789abcdef") == ""})
		}
	})
	lire(`max by (instance) (last_over_time(mirador_conteneurs_moteur_info{moteur="podman"}[15m]))`, func(m string, _ alertes.Echantillon) {
		if p := par[m]; p != nil {
			p.Outil = "podman"
		}
	})
	refuse := map[string]bool{}
	lire(`max by (instance) (last_over_time(mirador_docker_place_refusee`+fenetrePlace+`)) > 0`, func(m string, _ alertes.Echantillon) {
		refuse[m] = true
		if p := par[m]; p != nil {
			p.Refuse = true
		}
	})
	lire(`max by (instance) (last_over_time(node_docker_up[15m])) > 0`, func(m string, _ alertes.Echantillon) {
		switch {
		case refuse[m]:
			v.Refusees = append(v.Refusees, m)
		case par[m] == nil:
			v.Attente = append(v.Attente, m)
		}
	})
	for _, p := range par {
		p.preparer()
		if p.ImagesInutiles+p.VolumesInutiles == 0 && p.Cache < 1e6 {
			if !p.Refuse {
				v.Propres = append(v.Propres, p.Machine)
			}
			continue
		}
		v.Octets += p.Octets
		v.Images += p.ImagesInutiles
		v.Volumes += p.VolumesInutiles
		v.Machines = append(v.Machines, *p)
	}
	slices.SortFunc(v.Machines, func(a, b placeMachine) int {
		return cmp.Or(cmp.Compare(b.Octets, a.Octets), comparerNaturel(a.Machine, b.Machine))
	})
	for _, l := range [][]string{v.Propres, v.Refusees, v.Attente} {
		slices.SortFunc(l, comparerNaturel)
	}
	jour := func(s *string) { // « 2026-03-01 » → « 01/03/2026 »
		if d, err := time.Parse(time.DateOnly, *s); err == nil {
			*s = dateFin{Le: d}.Jour(q.l)
		} else {
			*s = ""
		}
	}
	for _, p := range v.Machines {
		for i := range p.Libres {
			jour(&p.Libres[i].Cree)
		}
		for i := range p.Volumes {
			jour(&p.Volumes[i].Cree)
		}
	}
	v.Incomplet = lectures.ratee.Load()
	c.rendre(q, "place-docker", "Place à récupérer", "conteneurs", v)
}

// preparer : ordre des listes et commandes à copier. Chaque image et chaque
// volume est nommé : pas de « prune -a », qui prendrait aussi ce qui est
// arrivé depuis le relevé.
func (p *placeMachine) preparer() {
	slices.SortFunc(p.Libres, func(a, b imageInutile) int {
		return cmp.Or(cmp.Compare(b.Octets, a.Octets), comparerNaturel(a.Nom, b.Nom), cmp.Compare(a.ID, b.ID))
	})
	slices.SortFunc(p.Volumes, func(a, b volumeInutile) int {
		return cmp.Or(b2i(a.Anonyme)-b2i(b.Anonyme), comparerNaturel(a.Nom, b.Nom))
	})
	var noms, volumes, cmds []string
	for _, i := range p.Libres {
		switch {
		case i.Nom == "":
			p.SansNom++
		case reImageDocker.MatchString(i.Nom):
			noms = append(noms, i.Nom)
		}
	}
	debut := "sudo " + p.Outil + " "
	if p.SansNom > 0 {
		cmds = append(cmds, debut+"image prune")
	}
	if p.Cache >= 1e6 && p.Outil == "docker" {
		cmds = append(cmds, debut+"builder prune")
	}
	if len(noms) > 0 {
		cmds = append(cmds, debut+"image rm "+strings.Join(noms, " "))
	}
	// Une seule commande pour le shell : sinon, collée d'un coup, la ligne
	// suivante répondrait à la question de « prune ».
	p.CmdImages = strings.Join(cmds, " &&\n")
	for _, x := range p.Volumes {
		if reVolumeDocker.MatchString(x.Nom) {
			volumes = append(volumes, x.Nom)
		}
	}
	if len(volumes) > 0 {
		l := strings.Join(volumes, " ")
		p.CmdVoir = "for v in " + l + "; do sudo du -sh \"$(" + debut + "volume inspect -f '{{.Mountpoint}}' \"$v\")\"; done"
		p.CmdV = debut + "volume rm " + l
	}
	p.Octets = math.Max(p.Octets, 0)
}
